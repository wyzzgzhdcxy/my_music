//! 只在读取封面时缩放。曲库扫描不改文件，内嵌图片不写回音频。
use crate::core::config::write_file;
use anyhow::{Context, Result, ensure};
use gpui_kit::{Image, ImageFormat as GpuiFormat};
use image::{
    AnimationDecoder, Frame, ImageFormat, ImageReader,
    codecs::{
        gif::{GifDecoder, GifEncoder, Repeat},
        jpeg::JpegEncoder,
        png::PngDecoder,
        webp::WebPDecoder,
    },
    imageops::FilterType,
    metadata::LoopCount,
};
use std::{
    fs, io::Cursor, os::windows::process::CommandExt, path::Path, process::Command, sync::Arc,
};

const WIDTH: u32 = 512;

fn target_height(w: u32, h: u32) -> u32 {
    // 用 64 位计算并四舍五入，极宽图至少保留一行。
    ((h as u64 * WIDTH as u64 + (w / 2) as u64) / w as u64).max(1) as u32
}

fn gif(bytes: &[u8], height: u32) -> Result<Vec<u8>> {
    let mut out = Vec::new();
    let decoder = GifDecoder::new(Cursor::new(bytes))?;
    let mut encoder = GifEncoder::new_with_speed(&mut out, 10);
    encoder.set_repeat(match decoder.loop_count() {
        LoopCount::Infinite => Repeat::Infinite,
        LoopCount::Finite(n) => Repeat::Finite(n.get() as u16),
    })?;
    for frame in decoder.into_frames() {
        let frame = frame?;
        let resized = image::imageops::resize(frame.buffer(), WIDTH, height, FilterType::Triangle);
        encoder.encode_frame(Frame::from_parts(resized, 0, 0, frame.delay()))?;
    }
    drop(encoder);
    Ok(out)
}

fn animation(bytes: &[u8], format: ImageFormat) -> Result<Option<(LoopCount, image::Frames<'_>)>> {
    let input = Cursor::new(bytes);
    match format {
        ImageFormat::WebP => {
            let d = WebPDecoder::new(input)?;
            if d.has_animation() {
                return Ok(Some((d.loop_count(), d.into_frames())));
            }
        }
        ImageFormat::Png => {
            let d = PngDecoder::new(input)?;
            if d.is_apng()? {
                let d = d.apng()?;
                return Ok(Some((d.loop_count(), d.into_frames())));
            }
        }
        _ => {}
    }
    Ok(None)
}

// image 仅提供静态 WebP 和 PNG 编码，动图交给 FFmpeg，禁止丢帧后覆盖。
fn animated(
    bytes: &[u8],
    format: ImageFormat,
    height: u32,
    loops: LoopCount,
    mut frames: image::Frames<'_>,
) -> Result<Vec<u8>> {
    let count = frames.try_fold(0usize, |n, f| f.map(|_| n + 1))?;
    let loops = match loops {
        LoopCount::Infinite => 0,
        LoopCount::Finite(n) => n.get(),
    };
    let dir = tempfile::tempdir()?;
    let webp = format == ImageFormat::WebP;
    let input = dir.path().join(if webp { "in.webp" } else { "in.apng" });
    let output = dir.path().join(if webp { "out.webp" } else { "out.apng" });
    fs::write(&input, bytes)?;
    let mut cmd = Command::new("ffmpeg.exe");
    cmd.creation_flags(0x08000000)
        .args([
            "-nostdin",
            "-v",
            "error",
            "-xerror",
            "-protocol_whitelist",
            "file",
            "-f",
            if webp { "webp_anim" } else { "apng" },
            "-i",
        ])
        .arg(input)
        .args([
            "-an",
            "-vf",
            &format!("scale={WIDTH}:{height}:flags=lanczos"),
            "-fps_mode",
            "passthrough",
        ]);
    if webp {
        cmd.args(["-c:v", "libwebp_anim", "-lossless", "1", "-loop"]);
    } else {
        cmd.args(["-c:v", "apng", "-plays"]);
    }
    ensure!(
        cmd.arg(loops.to_string()).arg(&output).status()?.success(),
        "动态封面缩放失败"
    );
    let out = fs::read(output)?;
    let (_, mut result) = animation(&out, format)?.context("动图编码失败")?;
    ensure!(
        result.try_fold(0usize, |n, f| f.map(|_| n + 1))? == count,
        "动图帧数发生变化"
    );
    drop(result);
    Ok(out)
}

fn resize(bytes: &[u8], format: ImageFormat, height: u32) -> Result<Vec<u8>> {
    let out = if format == ImageFormat::Gif {
        gif(bytes, height)?
    } else if let Some((loops, frames)) = animation(bytes, format)? {
        animated(bytes, format, height, loops, frames)?
    } else {
        let original = ImageReader::with_format(Cursor::new(bytes), format).decode()?;
        let small = original.resize_exact(WIDTH, height, FilterType::Lanczos3);
        drop(original);
        let mut out = Vec::new();
        if format == ImageFormat::Jpeg {
            JpegEncoder::new_with_quality(&mut out, 90).encode_image(&small)?;
        } else {
            small.write_to(&mut Cursor::new(&mut out), format)?;
        }
        out
    };
    let check = ImageReader::with_format(Cursor::new(&out), format).decode()?;
    ensure!(
        (check.width(), check.height()) == (WIDTH, height),
        "封面尺寸校验失败"
    );
    Ok(out)
}

/// 按文件内容识别格式，兼容旧缓存中扩展名为 jpg 的其他格式。
fn prepare(bytes: Vec<u8>) -> Result<(Arc<Image>, bool)> {
    let format = image::guess_format(&bytes)?;
    let kind = match format {
        ImageFormat::Jpeg => GpuiFormat::Jpeg,
        ImageFormat::Png => GpuiFormat::Png,
        ImageFormat::Bmp => GpuiFormat::Bmp,
        ImageFormat::Gif => GpuiFormat::Gif,
        ImageFormat::WebP => GpuiFormat::Webp,
        _ => anyhow::bail!("不支持的封面格式"),
    };
    let (w, h) = ImageReader::with_format(Cursor::new(&bytes), format).into_dimensions()?;
    ensure!(w > 0 && h > 0, "封面尺寸无效");
    if w > WIDTH {
        match resize(&bytes, format, target_height(w, h)) {
            Ok(small) => return Ok((Arc::new(Image::from_bytes(kind, small)), true)),
            // 例如当前设备没有支持动态 WebP 的 FFmpeg，让 GPUI 仍可显示原图。
            Err(err) => eprintln!("封面缩放失败，保留原图：{err}"),
        }
    }
    Ok((Arc::new(Image::from_bytes(kind, bytes)), false))
}

pub fn local(path: &Path) -> Option<Arc<Image>> {
    if path.file_stem()?.eq_ignore_ascii_case("background") {
        return None;
    }
    let before = fs::symlink_metadata(path).ok()?;
    let bytes = fs::read(path).ok()?;
    let (image, changed) = prepare(bytes).ok()?;
    // 只替换已成功缩放的普通文件。只读曲库也能显示小图。
    if changed
        && before.is_file()
        && !before.permissions().readonly()
        && let Ok(now) = fs::symlink_metadata(path)
        && now.is_file()
        && now.len() == before.len()
        && now.modified().ok() == before.modified().ok()
        && let Err(e) = write_file(path, image.bytes())
    {
        eprintln!("封面写回失败：{e}");
    }
    Some(image)
}

pub fn embedded(bytes: Vec<u8>) -> Option<Arc<Image>> {
    prepare(bytes).ok().map(|(img, _)| img)
}

pub fn download(path: &Path, bytes: Vec<u8>) -> Result<Arc<Image>> {
    let (img, _) = prepare(bytes)?;
    // 名为 background 的曲目不能覆盖共用背景图。
    if !path
        .file_stem()
        .is_some_and(|s| s.eq_ignore_ascii_case("background"))
    {
        write_file(path, img.bytes())?;
    }
    Ok(img)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample(w: u32, h: u32, format: ImageFormat) -> Vec<u8> {
        let mut out = Cursor::new(Vec::new());
        image::RgbImage::from_pixel(w, h, image::Rgb([34, 67, 154]))
            .write_to(&mut out, format)
            .unwrap();
        out.into_inner()
    }

    fn size(bytes: &[u8]) -> (u32, u32) {
        ImageReader::new(Cursor::new(bytes))
            .with_guessed_format()
            .unwrap()
            .into_dimensions()
            .unwrap()
    }

    #[test]
    fn local_replacement_keeps_format_and_is_idempotent() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("歌曲.jpg");
        for format in [
            ImageFormat::Jpeg,
            ImageFormat::Png,
            ImageFormat::Bmp,
            ImageFormat::WebP,
        ] {
            let bytes = sample(1024, 257, format);
            fs::write(&path, &bytes).unwrap();
            let img = local(&path).unwrap();
            assert_eq!(size(img.bytes()), (512, 129));
            assert_eq!(image::guess_format(img.bytes()).unwrap(), format);
            assert_eq!(fs::read(&path).unwrap(), img.bytes());
            assert!(!prepare(fs::read(&path).unwrap()).unwrap().1);
            assert_eq!(local(&path).unwrap().bytes(), img.bytes());
        }
        assert_eq!(target_height(2048, 1), 1);
    }

    #[test]
    fn small_background_and_corrupt_files_are_untouched() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("local.png");
        for w in [256, 512] {
            let data = sample(w, 640, ImageFormat::Png);
            fs::write(&path, &data).unwrap();
            assert_eq!(local(&path).unwrap().bytes(), data);
            assert_eq!(fs::read(&path).unwrap(), data);
        }
        let data = sample(640, 32, ImageFormat::Png);
        let bg = dir.path().join("Background.png");
        fs::write(&bg, &data).unwrap();
        assert!(local(&bg).is_none());
        assert_eq!(fs::read(&bg).unwrap(), data);
        let truncated = &data[..data.len() / 2];
        fs::write(&path, truncated).unwrap();
        let _ = local(&path);
        assert_eq!(fs::read(path).unwrap(), truncated);
    }

    #[test]
    fn portrait_download_embedded_and_builtin() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("cache.jpg");
        let data = sample(640, 960, ImageFormat::Jpeg);
        assert_eq!(size(embedded(data.clone()).unwrap().bytes()), (512, 768));
        let img = download(&path, data).unwrap();
        assert_eq!(size(img.bytes()), (512, 768));
        assert_eq!(img.bytes(), fs::read(path).unwrap());
        assert_eq!(
            size(include_bytes!(concat!(
                env!("OUT_DIR"),
                "/default_cover.jpeg"
            ))),
            (512, 512)
        );
    }

    fn two_frames() -> Vec<u8> {
        let mut data = Vec::new();
        let mut encoder = GifEncoder::new(&mut data);
        for c in [0, 255] {
            let frame = image::RgbaImage::from_pixel(768, 48, image::Rgba([c, 60, 130, 255]));
            encoder
                .encode_frame(Frame::from_parts(
                    frame,
                    0,
                    0,
                    image::Delay::from_numer_denom_ms(100, 1),
                ))
                .unwrap();
        }
        drop(encoder);
        data
    }

    #[test]
    fn gif_animation_survives_resize() {
        let (img, changed) = prepare(two_frames()).unwrap();
        assert!(changed);
        let frames = GifDecoder::new(Cursor::new(img.bytes()))
            .unwrap()
            .into_frames()
            .collect_frames()
            .unwrap();
        assert_eq!(frames.len(), 2);
        for frame in frames {
            assert_eq!(frame.buffer().dimensions(), (512, 32));
            assert_eq!(frame.delay().numer_denom_ms(), (100, 1));
        }
    }

    #[test]
    #[ignore = "需要支持动态 WebP 与 APNG 的 FFmpeg"]
    fn animated_webp_and_png_keep_both_frames() {
        let dir = tempfile::tempdir().unwrap();
        let gif = dir.path().join("frames.gif");
        fs::write(&gif, two_frames()).unwrap();
        for ext in ["webp", "apng"] {
            let path = dir.path().join(format!("out.{ext}"));
            let status = Command::new("ffmpeg.exe")
                .args(["-nostdin", "-v", "error", "-i"])
                .arg(&gif)
                .arg(&path)
                .status()
                .unwrap();
            assert!(status.success());
            let data = fs::read(&path).unwrap();
            let format = image::guess_format(&data).unwrap();
            let out = resize(&data, format, 32).unwrap();
            assert_eq!(size(&out), (512, 32));
            assert_eq!(animation(&out, format).unwrap().unwrap().1.count(), 2);
        }
    }
}
