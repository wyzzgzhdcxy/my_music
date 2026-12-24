//! 曲目信息、封面和 LRC 文本。音频只从用户选择的本地目录读取。
use super::library::{Track, key, picture};
use crate::core::config::{home, write_file};
use anyhow::{Context, Result, ensure};
use reqwest::blocking::{Client, Response};
use serde::Deserialize;
use std::{io::Read, path::PathBuf, time::Duration};

#[derive(Deserialize)]
pub struct Label {
    pub name: String,
}
#[derive(Deserialize)]
pub struct Song {
    pub id: u64,
    pub name: String,
    pub artists: Vec<Label>,
    pub album: Label,
    #[serde(default)]
    pub duration: u64,
}
impl Song {
    pub fn artists(&self) -> String {
        self.artists
            .iter()
            .map(|a| a.name.as_str())
            .collect::<Vec<_>>()
            .join(" / ")
    }
}
#[derive(Deserialize)]
struct Search {
    result: Songs,
}
#[derive(Deserialize)]
struct Songs {
    #[serde(default)]
    songs: Vec<Song>,
}

fn client() -> Result<Client> {
    Ok(Client::builder()
        .timeout(Duration::from_secs(12))
        .https_only(true)
        .user_agent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) MyMusic/1.0")
        .build()?)
}
fn bytes(response: Response, max: u64) -> Result<Vec<u8>> {
    let mut buf = Vec::new();
    response
        .error_for_status()?
        .take(max + 1)
        .read_to_end(&mut buf)?;
    ensure!(buf.len() as u64 <= max, "响应过大");
    Ok(buf)
}

pub fn search(term: &str) -> Result<Vec<Song>> {
    ensure!(!term.trim().is_empty(), "请先输入关键词");
    let res = client()?
        .get("https://music.163.com/api/search/get/")
        .header("Referer", "https://music.163.com/")
        .query(&[("s", term), ("type", "1"), ("limit", "30"), ("offset", "0")])
        .send()?;
    let data: Search =
        serde_json::from_slice(&bytes(res, 4 << 20)?).context("搜索服务未返回有效结果")?;
    Ok(data.result.songs)
}

fn matched_song(track: &Track) -> Result<Song> {
    let name = format!("{} {}", track.meta.artist, track.meta.title);
    search(name.trim())?
        .into_iter()
        .find(|s| {
            key(&s.name) == key(&track.meta.title)
                && (track.meta.artist.is_empty()
                    || key(&s.artists()).contains(&key(&track.meta.artist)))
        })
        .context("没有匹配的曲目")
}

fn cover(track: &Track, song: &Song) -> Result<PathBuf> {
    let client = client()?;
    let res = client
        .get("https://music.163.com/api/song/detail/")
        .header("Referer", "https://music.163.com/")
        .query(&[
            ("id", song.id.to_string()),
            ("ids", format!("[{}]", song.id)),
        ])
        .send()?;
    let data: serde_json::Value = serde_json::from_slice(&bytes(res, 4 << 20)?)?;
    let raw = data["songs"][0]["album"]["picUrl"]
        .as_str()
        .context("无封面")?;
    let url = reqwest::Url::parse(&raw.replacen("http://", "https://", 1))?;
    ensure!(
        url.host_str()
            .is_some_and(|h| h.ends_with(".music.126.net") || h.ends_with(".music.163.com")),
        "未知图片地址"
    );
    let buf = bytes(client.get(url).send()?, 10 << 20)?;
    ensure!(picture(buf.clone()).is_some(), "封面格式无效");
    let path = home().join("cover").join(format!("{}.jpg", track.name));
    write_file(&path, &buf)?;
    Ok(path)
}

fn synced_text(response: Response, pointer: &str) -> Result<String> {
    let data: serde_json::Value = serde_json::from_slice(&bytes(response, 2 << 20)?)?;
    let text = data
        .pointer(pointer)
        .and_then(|v| v.as_str())
        .context("没有歌词")?;
    ensure!(
        crate::core::lyrics::Lyrics::parse(text).timed,
        "没有同步时间戳"
    );
    Ok(text.to_owned())
}

fn lrclib(track: &Track) -> Result<String> {
    ensure!(!track.meta.artist.is_empty(), "缺少歌手");
    let response = client()?
        .get("https://lrclib.net/api/get")
        .timeout(Duration::from_secs(5))
        .query(&[
            ("artist_name", track.meta.artist.as_str()),
            ("track_name", track.meta.title.as_str()),
            ("duration", &format!("{:.0}", track.meta.seconds)),
        ])
        .send()?;
    synced_text(response, "/syncedLyrics")
}

fn netease_text(song: &Song) -> Result<String> {
    let response = client()?
        .get("https://music.163.com/api/song/lyric")
        .header("Referer", "https://music.163.com/")
        .query(&[("id", song.id.to_string()), ("lv", "1".into())])
        .send()?;
    synced_text(response, "/lrc/lyric")
}

/// 只在用户启用联网匹配且本地缺失时调用。同一首歌只搜索一次。
pub fn supplement(track: &Track, need_cover: bool, need_text: bool) -> super::library::Details {
    use crate::core::lyrics::Lyrics;
    let mut text = need_text.then(|| lrclib(track).ok()).flatten();
    let song = if need_cover || (need_text && text.is_none()) {
        matched_song(track).ok()
    } else {
        None
    };
    if let Some(song) = &song
        && need_text
        && text.is_none()
    {
        text = netease_text(song).ok();
    }
    if let Some(s) = &text {
        let path = home().join("lyrics").join(format!("{}.lrc", track.name));
        let _ = write_file(&path, s.as_bytes());
    }
    let image = if need_cover {
        song.and_then(|s| cover(track, &s).ok())
            .and_then(|path| std::fs::read(path).ok())
            .and_then(picture)
    } else {
        None
    };
    super::library::Details {
        cover: image,
        lyrics: Lyrics::parse(text.as_deref().unwrap_or_default()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    #[ignore = "需要连接网易云公开搜索接口，仅验证元数据"]
    fn search_metadata() {
        assert!(!search("test").unwrap().is_empty());
    }
}
