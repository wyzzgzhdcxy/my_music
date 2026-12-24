//! 解码在后台执行。音频回调每收集一帧就尝试交给频谱分析器，不等待 UI。
use anyhow::{Context, Result, ensure};
use rodio::{Decoder, OutputStream, OutputStreamBuilder, Sink, Source, source::SeekError};
use rustfft::{Fft, FftPlanner, num_complex::Complex32};
use std::{
    fs::File,
    io::BufReader,
    os::windows::process::CommandExt,
    path::Path,
    process::Command,
    sync::{Arc, Mutex},
    time::Duration,
};

const N: usize = 2048;
pub const BANDS: usize = 32;
type Samples = Arc<Mutex<Option<[f32; N]>>>;

pub struct Decoded {
    source: Decoder<BufReader<File>>,
    // 转码后的临时 WAV 和解码器同生命周期，切歌时自动回收。
    _temp: Option<tempfile::TempPath>,
    block: [f32; N],
    next: usize,
    channel: u16,
    samples: Samples,
}

pub fn decode(path: &Path) -> Result<Decoded> {
    let (source, temp) = match Decoder::try_from(File::open(path)?) {
        Ok(src) => (src, None),
        Err(_) => {
            let tmp = tempfile::Builder::new()
                .suffix(".wav")
                .tempfile()?
                .into_temp_path();
            let status = Command::new("ffmpeg.exe")
                .creation_flags(0x08000000)
                .args([
                    "-nostdin",
                    "-loglevel",
                    "error",
                    "-y",
                    "-protocol_whitelist",
                    "file",
                    "-i",
                ])
                .arg(path)
                .args(["-map", "0:a:0", "-vn", "-acodec", "pcm_s16le"])
                .arg(&tmp)
                .status()
                .context("无法直接解码，请安装 FFmpeg 并加入 PATH")?;
            ensure!(status.success(), "FFmpeg 无法解码此文件");
            (Decoder::try_from(File::open(&tmp)?)?, Some(tmp))
        }
    };
    Ok(Decoded {
        source,
        _temp: temp,
        block: [0.; N],
        next: 0,
        channel: 0,
        samples: Default::default(),
    })
}
impl Iterator for Decoded {
    type Item = f32;
    fn next(&mut self) -> Option<f32> {
        let value = self.source.next()?;
        if self.channel == 0 {
            self.block[self.next] = value;
            self.next += 1;
            if self.next == N {
                if let Ok(mut slot) = self.samples.try_lock() {
                    *slot = Some(self.block)
                }
                self.next = 0;
            }
        }
        self.channel = (self.channel + 1) % self.channels();
        Some(value)
    }
}
impl Source for Decoded {
    fn current_span_len(&self) -> Option<usize> {
        self.source.current_span_len()
    }
    fn channels(&self) -> u16 {
        self.source.channels()
    }
    fn sample_rate(&self) -> u32 {
        self.source.sample_rate()
    }
    fn total_duration(&self) -> Option<Duration> {
        self.source.total_duration()
    }
    fn try_seek(&mut self, pos: Duration) -> Result<(), SeekError> {
        self.source.try_seek(pos)?;
        self.next = 0;
        self.channel = 0;
        if let Ok(mut slot) = self.samples.try_lock() {
            *slot = None;
        }
        Ok(())
    }
}

pub struct Player {
    pub sink: Arc<Sink>,
    _output: OutputStream,
    samples: Samples,
    rate: f32,
    fft: Arc<dyn Fft<f32>>,
    pub bars: [f32; BANDS],
    pub duration: f32,
}
impl Player {
    pub fn open(src: Decoded, volume: f32) -> Result<Self> {
        let output = OutputStreamBuilder::open_default_stream().context("无法打开音频输出设备")?;
        let sink = Arc::new(Sink::connect_new(output.mixer()));
        sink.pause();
        sink.set_volume(volume);
        let duration = src.total_duration().map_or(0., |d| d.as_secs_f32());
        let samples = src.samples.clone();
        let rate = src.sample_rate() as f32;
        sink.append(src);
        Ok(Self {
            sink,
            _output: output,
            samples,
            rate,
            fft: FftPlanner::new().plan_fft_forward(N),
            bars: [0.; BANDS],
            duration,
        })
    }
    pub fn spectrum(&mut self) {
        let Some(block) = self.samples.lock().ok().and_then(|mut slot| slot.take()) else {
            return;
        };
        let mut bins = std::array::from_fn::<_, N, _>(|i| {
            let window = 0.5 - 0.5 * (std::f32::consts::TAU * i as f32 / N as f32).cos();
            Complex32::new(block[i] * window, 0.)
        });
        self.fft.process(&mut bins);
        let edge = |band: usize| {
            ((N as f32 / self.rate) * 42. * 400_f32.powf(band as f32 / BANDS as f32)) as usize
        };
        for (i, bar) in self.bars.iter_mut().enumerate() {
            let start = edge(i).clamp(1, N / 2 - 1);
            let end = edge(i + 1).clamp(start + 1, N / 2);
            let peak = bins[start..end].iter().map(|c| c.norm()).fold(0., f32::max);
            let value = ((peak / 512.).max(0.0001).log10() / 3.5 + 1.).clamp(0., 1.);
            *bar = value.max(*bar * 0.82);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;

    // 1 秒无声 PCM 数据。只测试解码和采样，不需要系统输出设备。
    fn silent_wav(path: &Path) {
        let mut file = File::create(path).unwrap();
        file.write_all(b"RIFF\xa4\x3e\0\0WAVEfmt \x10\0\0\0\x01\0\x01\0\x40\x1f\0\0\x80\x3e\0\0\x02\0\x10\0data\x80\x3e\0\0").unwrap();
        file.set_len(44 + 16000).unwrap();
    }

    #[test]
    fn decode_seek_and_sample() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("静音.wav");
        silent_wav(&path);
        let mut src = decode(&path).unwrap();
        assert!(src._temp.is_none());
        assert_eq!(src.total_duration(), Some(Duration::from_secs(1)));
        assert_eq!(src.by_ref().take(N).count(), N);
        assert!(src.samples.lock().unwrap().is_some());
        src.try_seek(Duration::from_millis(500)).unwrap();
        assert!(src.samples.lock().unwrap().is_none());
        assert_eq!(src.next(), Some(0.));
    }

    #[test]
    #[ignore = "需要 PATH 中的 FFmpeg"]
    fn wma_fallback_cleans_up() {
        let dir = tempfile::tempdir().unwrap();
        let wav = dir.path().join("静音.wav");
        let wma = dir.path().join("静音.wma");
        silent_wav(&wav);
        let status = Command::new("ffmpeg.exe")
            .args(["-nostdin", "-loglevel", "error", "-i"])
            .arg(wav)
            .args(["-ar", "44100", "-c:a", "wmav2"])
            .arg(&wma)
            .status()
            .unwrap();
        assert!(status.success());
        let mut src = decode(&wma).unwrap();
        let tmp = src._temp.as_ref().unwrap().to_path_buf();
        assert!(src.next().is_some() && tmp.is_file());
        drop(src);
        assert!(!tmp.exists());
    }
}
