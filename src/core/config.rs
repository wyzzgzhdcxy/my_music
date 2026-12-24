use anyhow::{Result, ensure};
use serde::{Deserialize, Serialize};
use std::{
    fs,
    io::Write,
    path::{Path, PathBuf},
};

pub fn legacy() -> PathBuf {
    PathBuf::from(std::env::var_os("LOCALAPPDATA").unwrap_or_else(|| ".".into())).join("my_music")
}
pub fn home() -> PathBuf {
    legacy().join("gpui")
}

pub fn write_file(path: &Path, data: &[u8]) -> Result<()> {
    let parent = path.parent().ok_or_else(|| anyhow::anyhow!("无效路径"))?;
    fs::create_dir_all(parent)?;
    let mut tmp = tempfile::NamedTempFile::new_in(parent)?;
    tmp.write_all(data)?;
    tmp.persist(path)?;
    Ok(())
}

#[derive(Default, Clone, Copy, Serialize, Deserialize, PartialEq, Debug)]
pub enum Mode {
    #[default]
    Sequence,
    Repeat,
    Shuffle,
}
impl Mode {
    pub fn next(self) -> Self {
        match self {
            Self::Sequence => Self::Repeat,
            Self::Repeat => Self::Shuffle,
            Self::Shuffle => Self::Sequence,
        }
    }
    pub fn advance(self, index: usize, count: usize, back: bool, ended: bool) -> usize {
        if count <= 1 {
            return 0;
        }
        match self {
            Self::Repeat if ended => index,
            Self::Shuffle => (index + fastrand::usize(1..count)) % count,
            _ if back => (index + count - 1) % count,
            _ => (index + 1) % count,
        }
    }
}

#[derive(Clone, Serialize, Deserialize, PartialEq)]
#[serde(default)]
pub struct Theme {
    // RRGGBBAA，保留旧版半透明标题与歌词。
    pub colors: [u32; 7],
    pub enabled: bool,
    pub background: Option<PathBuf>,
}
impl Default for Theme {
    fn default() -> Self {
        Self {
            colors: [
                0x000000ff, 0xffffffff, 0x74b9ffff, 0xffffffff, 0xffffffff, 0xffffff80, 0xffffff61,
            ],
            enabled: true,
            background: None,
        }
    }
}
fn css(s: &str) -> Option<u32> {
    if let Some(hex) = s.strip_prefix('#') {
        let n = u32::from_str_radix(hex, 16).ok()?;
        return match hex.len() {
            6 => Some(n << 8 | 255),
            8 => Some(n),
            _ => None,
        };
    }
    let v = s
        .strip_prefix("rgba(")?
        .strip_suffix(')')?
        .split(',')
        .map(str::trim)
        .collect::<Vec<_>>();
    let [r, g, b, a] = v.as_slice() else {
        return None;
    };
    Some(u32::from_be_bytes([
        r.parse().ok()?,
        g.parse().ok()?,
        b.parse().ok()?,
        (a.parse::<f32>().ok()?.clamp(0., 1.) * 255.).round() as u8,
    ]))
}
impl Theme {
    fn legacy(dir: &Path) -> Self {
        let mut theme = Self::default();
        let bg = dir.join("background.png");
        if bg.is_file() {
            theme.background = Some(bg)
        }
        if let Ok(bytes) = fs::read(dir.join("settings.json"))
            && let Ok(value) = serde_json::from_slice::<serde_json::Value>(&bytes)
        {
            theme.enabled = value["bgImageEnabled"].as_bool().unwrap_or(true);
            for (i, key) in [
                "bgColor",
                "btnColor",
                "vizColor",
                "lyricColor",
                "titleColor",
                "titlebarColor",
                "lyricsColor",
            ]
            .iter()
            .enumerate()
            {
                if let Some(color) = value[*key].as_str().and_then(css) {
                    theme.colors[i] = color;
                }
            }
        }
        theme
    }
    pub fn export(&self, dir: &Path) -> Result<()> {
        let target = dir.join("我的音乐盒主题");
        fs::create_dir(&target)?;
        let mut theme = self.clone();
        if let Some(bg) = &self.background {
            let name = format!(
                "background.{}",
                bg.extension().and_then(|e| e.to_str()).unwrap_or("png")
            );
            fs::copy(bg, target.join(&name))?;
            theme.background = Some(name.into());
        }
        write_file(
            &target.join("theme.json"),
            &serde_json::to_vec_pretty(&theme)?,
        )
    }
    pub fn import(file: &Path) -> Result<Self> {
        let bytes = fs::read(file)?;
        let value: serde_json::Value = serde_json::from_slice(&bytes)?;
        let dir = file.parent().unwrap_or(Path::new("."));
        if value.get("bgColor").is_some() && file.ends_with("settings.json") {
            return Ok(Self::legacy(dir));
        }
        ensure!(value.get("colors").is_some(), "无效的主题文件");
        let mut theme: Self = serde_json::from_value(value)?;
        if let Some(bg) = &theme.background {
            ensure!(
                bg.file_name() == Some(bg.as_os_str()) && dir.join(bg).is_file(),
                "主题背景文件无效"
            );
            theme.background = Some(dir.join(bg));
        }
        Ok(theme)
    }
}

#[derive(Clone, Serialize, Deserialize, PartialEq)]
#[serde(default)]
pub struct State {
    pub folder: Option<PathBuf>,
    pub track: Option<PathBuf>,
    pub position: f32,
    pub duration: f32,
    /// 旧版没有记录播放开关，升级后在有进度时续播。
    pub was_playing: Option<bool>,
    pub volume: f32,
    pub muted: bool,
    pub mode: Mode,
    pub bounds: Option<[f32; 4]>,
    pub pinned: bool,
    pub theme: Theme,
    pub online_metadata: bool,
}
impl Default for State {
    fn default() -> Self {
        Self {
            folder: None,
            track: None,
            position: 0.,
            duration: 0.,
            was_playing: None,
            volume: 1.,
            muted: false,
            mode: Mode::Sequence,
            bounds: None,
            pinned: false,
            theme: Theme::default(),
            online_metadata: false,
        }
    }
}
impl State {
    pub fn resume_playback(&self) -> bool {
        self.was_playing.unwrap_or(self.position > 0.)
    }

    pub fn load() -> Self {
        let mut state: Self = fs::read(home().join("state.json"))
            .ok()
            .and_then(|b| serde_json::from_slice(&b).ok())
            .unwrap_or_else(|| Self {
                theme: Theme::legacy(&legacy().join("theme")),
                ..Self::default()
            });
        state.position = state.position.clamp(0., 864000.);
        state.duration = state.duration.clamp(0., 864000.);
        state.volume = state.volume.clamp(0., 1.);
        state
    }
    pub fn save(&self) -> Result<()> {
        write_file(
            &home().join("state.json"),
            &serde_json::to_vec_pretty(self)?,
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn resume_respects_pause_and_old_settings() {
        let mut s: State = serde_json::from_str(r#"{"position":189.3}"#).unwrap();
        assert!(s.resume_playback());
        s.was_playing = Some(false);
        let restored: State = serde_json::from_slice(&serde_json::to_vec(&s).unwrap()).unwrap();
        assert!(!restored.resume_playback());
        assert!(!State::default().resume_playback());
    }
    #[test]
    fn order() {
        assert_eq!(Mode::Sequence.advance(0, 3, true, false), 2);
        assert_eq!(Mode::Sequence.advance(2, 3, false, true), 0);
        assert_eq!(Mode::Repeat.advance(1, 3, false, true), 1);
        assert_eq!(Mode::Repeat.advance(1, 3, false, false), 2);
        assert_ne!(Mode::Shuffle.advance(1, 3, false, true), 1);
        assert_eq!(Mode::Shuffle.advance(0, 1, false, true), 0);
    }
    #[test]
    fn themes() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("settings.json");
        fs::write(&file,r##"{"bgColor":"#abcd09","titlebarColor":"rgba(255, 255, 255, 0.3)","bgImageEnabled":false}"##).unwrap();
        let t = Theme::import(&file).unwrap();
        assert_eq!(t.colors[0], 0xabcd09ff);
        assert_eq!(t.colors[5], 0xffffff4d);
        assert!(!t.enabled);
        t.export(dir.path()).unwrap();
        assert!(Theme::import(&dir.path().join("我的音乐盒主题/theme.json")).unwrap() == t);
        fs::write(
            &file,
            r#"{"colors":[0,0,0,0,0,0,0],"background":"../private.png"}"#,
        )
        .unwrap();
        assert!(Theme::import(&file).is_err());
    }
}
