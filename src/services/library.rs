use crate::core::{
    config::{home, legacy, write_file},
    lyrics::Lyrics,
};
use anyhow::{Context, Result};
use lofty::{prelude::*, read_from_path};
use rusqlite::{Connection, OpenFlags};
use std::{
    collections::HashMap,
    fs,
    path::{Path, PathBuf},
    sync::Arc,
    time::SystemTime,
};

const FORMATS: &[&str] = &[
    "mp3", "flac", "wav", "m4a", "aac", "ogg", "wma", "ape", "opus", "aiff", "alac",
];
const PICTURES: &[&str] = &["jpg", "jpeg", "png", "webp", "gif", "bmp"];

pub fn key(name: &str) -> String {
    let mut name = name.to_lowercase().replace([' ', '　', '-', '—', '–'], "");
    for (code, c) in [
        ("26", "&"),
        ("3d", "="),
        ("3c", "<"),
        ("3e", ">"),
        ("27", "'"),
        ("22", "\""),
    ] {
        for prefix in ["_u00", "\\u00"] {
            name = name.replace(&format!("{prefix}{code}"), c)
        }
    }
    name
}

fn extension(path: &Path) -> String {
    path.extension()
        .unwrap_or_default()
        .to_string_lossy()
        .to_lowercase()
}
fn stem(path: &Path) -> String {
    path.file_stem()
        .unwrap_or_default()
        .to_string_lossy()
        .into_owned()
}

#[derive(Clone, Default, serde::Serialize, serde::Deserialize)]
pub struct Metadata {
    pub artist: String,
    pub title: String,
    pub seconds: f32,
    pub lyrics: bool,
    pub picture: bool,
}

impl Metadata {
    fn read(path: &Path) -> Self {
        let mut data = Self::default();
        if let Ok(file) = read_from_path(path) {
            data.seconds = file.properties().duration().as_secs_f32();
            if let Some(tag) = file.primary_tag().or_else(|| file.first_tag()) {
                data.artist = tag.artist().unwrap_or_default().trim().to_owned();
                data.title = tag.title().unwrap_or_default().trim().to_owned();
            }
            data.lyrics = file
                .tags()
                .iter()
                .any(|tag| tag.get_string(&ItemKey::Lyrics).is_some());
            data.picture = file.tags().iter().any(|tag| !tag.pictures().is_empty());
        }
        data.with_filename(path)
    }
    fn with_filename(mut self, path: &Path) -> Self {
        let name = stem(path);
        if let Some((artist, title)) = [" - ", " — ", " – ", "—", "–", "-"]
            .iter()
            .find_map(|sep| name.split_once(sep))
        {
            if self.artist.is_empty() {
                self.artist = artist.trim().to_string()
            }
            if self.title.is_empty() {
                self.title = title.trim().to_string()
            }
        }
        if self.title.is_empty() {
            self.title = name;
        }
        self
    }
}

type Fingerprint = (u64, Option<SystemTime>);
type Cache = HashMap<PathBuf, (Fingerprint, Metadata)>;

#[derive(Clone)]
pub struct Track {
    pub path: PathBuf,
    pub name: String,
    pub meta: Metadata,
    pub search: String,
    pub quality: &'static str,
    pub size: String,
    pub lyric: Option<PathBuf>,
    pub cover: Option<PathBuf>,
    fingerprint: Fingerprint,
    pub pending: bool,
}

#[derive(Default, Clone)]
pub struct Library {
    pub tracks: Vec<Track>,
    pub background: Option<PathBuf>,
}

impl Library {
    /// 只用已保存的路径构造首帧，磁盘检查由解码和目录扫描在后台完成。
    pub fn resume(folder: &Path, path: &Path, seconds: f32) -> Option<Self> {
        if path.parent() != Some(folder) || !FORMATS.contains(&extension(path).as_str()) {
            return None;
        }
        let mut track = Track::new(path.to_owned(), (0, None), None, &Sidecars::default());
        track.meta.seconds = seconds;
        track.size.clear();
        Some(Self {
            tracks: vec![track],
            background: None,
        })
    }
}

#[derive(Default)]
struct Sidecars {
    covers: HashMap<String, PathBuf>,
    lyrics: HashMap<String, PathBuf>,
}

impl Track {
    fn new(
        path: PathBuf,
        fingerprint: Fingerprint,
        metadata: Option<Metadata>,
        files: &Sidecars,
    ) -> Self {
        let name = stem(&path);
        let pending = metadata.is_none();
        let meta = metadata.unwrap_or_else(|| Metadata::default().with_filename(&path));
        let keys = [
            key(&name),
            key(&format!("{}{}", meta.artist, meta.title)),
            key(&meta.title),
        ];
        let matched =
            |map: &HashMap<String, PathBuf>| keys.iter().find_map(|k| map.get(k).cloned());
        let mb = fingerprint.0 as f64 / 1048576.;
        let quality = if matches!(
            extension(&path).as_str(),
            "flac" | "ape" | "wav" | "alac" | "aiff"
        ) {
            "无损"
        } else if mb < 6. {
            "流畅"
        } else if mb < 25. {
            "高清"
        } else {
            "超清"
        };
        Track {
            path,
            name,
            meta,
            quality,
            size: format!("{mb:.1} MB"),
            search: keys.join(" "),
            lyric: matched(&files.lyrics),
            cover: matched(&files.covers),
            fingerprint,
            pending,
        }
    }
    fn hydrate(&mut self, files: &Sidecars) {
        if self.pending {
            let meta = Metadata::read(&self.path);
            *self = Self::new(self.path.clone(), self.fingerprint, Some(meta), files);
        }
    }
}

fn index(dir: &Path, exts: &[&str], out: &mut HashMap<String, PathBuf>) {
    for entry in fs::read_dir(dir).into_iter().flatten().flatten() {
        let path = entry.path();
        if exts.contains(&extension(&path).as_str()) && path.is_file() {
            out.insert(key(&stem(&path)), path);
        }
    }
}

pub struct Scan {
    pub library: Arc<Library>,
    files: Sidecars,
    cache_path: PathBuf,
    dirty: bool,
}

impl Scan {
    /// 先交付可选曲的列表，剩下的文件只读取新增或变更的标签。
    pub fn finish(mut self, active: impl Fn() -> bool) -> Option<Arc<Library>> {
        if !self.dirty || !active() {
            return None;
        }
        let pending = self.library.tracks.iter().any(|t| t.pending);
        if pending {
            for track in &mut Arc::make_mut(&mut self.library).tracks {
                if !active() {
                    return None;
                }
                track.hydrate(&self.files);
            }
        }
        let entries = self
            .library
            .tracks
            .iter()
            .map(|t| (&t.path, (t.fingerprint, &t.meta)))
            .collect::<HashMap<_, _>>();
        if let Ok(data) = serde_json::to_vec(&entries)
            && active()
        {
            let _ = write_file(&self.cache_path, &data);
        }
        pending.then_some(self.library)
    }
}

pub fn scan(folder: &Path, current: Option<&Path>) -> Result<Scan> {
    scan_with(folder, current, &legacy(), &home())
}

fn scan_with(folder: &Path, current: Option<&Path>, shared: &Path, own: &Path) -> Result<Scan> {
    let cache_path = own.join("metadata.json");
    let mut cache: Cache = fs::read(&cache_path)
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default();
    let mut files = Sidecars::default();
    // 后索引的文件优先，音乐目录内的配套文件优先于共享缓存。
    for base in [own, shared, folder] {
        index(&base.join("cover"), PICTURES, &mut files.covers);
        index(&base.join("lyrics"), &["lrc"], &mut files.lyrics);
    }
    index(folder, &["lrc"], &mut files.lyrics);
    let background = files.covers.remove("background");
    let mut tracks = Vec::new();
    let mut dirty = false;
    for entry in fs::read_dir(folder).context("无法打开音乐目录")?.flatten() {
        let path = entry.path();
        if !FORMATS.contains(&extension(&path).as_str()) {
            continue;
        }
        let Ok(info) = entry.metadata() else { continue };
        if !info.is_file() {
            continue;
        }
        let fingerprint = (info.len(), info.modified().ok());
        let meta = cache
            .remove(&path)
            .filter(|(saved, _)| fingerprint.1.is_some() && *saved == fingerprint)
            .map(|(_, data)| data);
        dirty |= meta.is_none();
        tracks.push(Track::new(path, fingerprint, meta, &files));
    }
    tracks.sort_by_cached_key(|t| t.path.to_string_lossy().to_lowercase());
    if !tracks.is_empty() {
        let i = tracks
            .iter()
            .position(|t| Some(t.path.as_path()) == current)
            .unwrap_or(0);
        tracks[i].hydrate(&files);
    }
    Ok(Scan {
        library: Arc::new(Library { tracks, background }),
        files,
        cache_path,
        dirty: dirty || !cache.is_empty(),
    })
}
fn cached(db: &Path, path: &Path) -> Option<String> {
    let conn = Connection::open_with_flags(db, OpenFlags::SQLITE_OPEN_READ_ONLY).ok()?;
    let keys = [
        path.to_string_lossy().replace('\\', "/"),
        format!("{}.lrc", stem(path)),
    ];
    keys.iter().find_map(|k| {
        conn.query_row("SELECT content FROM lyrics WHERE filename=?1", [k], |r| {
            r.get::<_, String>(0)
        })
        .ok()
        .filter(|s| !s.trim().is_empty())
    })
}

pub struct Details {
    pub lyrics: Lyrics,
    pub cover: Option<Arc<gpui_kit::Image>>,
}
pub fn picture(bytes: Vec<u8>) -> Option<Arc<gpui_kit::Image>> {
    use gpui_kit::ImageFormat::*;
    let format = match bytes.as_slice() {
        [0xff, 0xd8, ..] => Jpeg,
        [137, 80, 78, 71, ..] => Png,
        [71, 73, 70, ..] => Gif,
        [66, 77, ..] => Bmp,
        _ if bytes.get(8..12) == Some(b"WEBP") => Webp,
        _ => return None,
    };
    Some(Arc::new(gpui_kit::Image::from_bytes(format, bytes)))
}

pub fn details(track: &Track) -> Details {
    let mut text = track
        .lyric
        .as_ref()
        .and_then(|p| fs::read(p).ok())
        .or_else(|| fs::read(home().join("lyrics").join(format!("{}.lrc", track.name))).ok())
        .map(|b| {
            let enc = encoding_rs::Encoding::for_bom(&b)
                .map(|(e, _)| e)
                .unwrap_or(encoding_rs::UTF_8);
            let (s, _, bad) = enc.decode(&b);
            if bad {
                encoding_rs::GBK.decode(&b).0.into_owned()
            } else {
                s.into_owned()
            }
        })
        .filter(|s| !s.trim().is_empty())
        .or_else(|| cached(Path::new("D:/myData/lyrics.db"), &track.path))
        .or_else(|| cached(&legacy().join("lyrics.db"), &track.path));
    let mut cover = track
        .cover
        .as_ref()
        .and_then(|p| fs::read(p).ok())
        .or_else(|| fs::read(home().join("cover").join(format!("{}.jpg", track.name))).ok())
        .and_then(picture);
    if ((track.meta.lyrics && text.is_none()) || (track.meta.picture && cover.is_none()))
        && let Ok(file) = read_from_path(&track.path)
    {
        for tag in file.tags() {
            if text.is_none() {
                text = tag.get_string(&ItemKey::Lyrics).map(str::to_owned)
            }
            if cover.is_none() {
                cover = tag
                    .pictures()
                    .first()
                    .and_then(|p| picture(p.data().to_vec()))
            }
        }
    }
    Details {
        lyrics: Lyrics::parse(text.as_deref().unwrap_or_default()),
        cover,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn initial_view_needs_no_disk_scan_and_rejects_other_folders() {
        let dir = Path::new("D:/missing");
        let p = dir.join("Artist - Title.mp3");
        let lib = Library::resume(dir, &p, 240.).unwrap();
        assert_eq!(lib.tracks[0].name, "Artist - Title");
        assert_eq!(lib.tracks[0].meta.seconds, 240.);
        assert!(Library::resume(Path::new("E:/other"), &p, 0.).is_none());
        assert!(Library::resume(dir, &dir.join("file.txt"), 0.).is_none());
    }
    #[test]
    fn priority_track_then_cached_incremental_scan() {
        let dir = tempfile::tempdir().unwrap();
        let root = dir.path();
        let a = root.join("a.wav");
        let b = root.join("b.wav");
        fs::write(&a, []).unwrap();
        fs::write(&b, []).unwrap();
        let scan = || scan_with(root, Some(&b), root, &root.join("cache")).unwrap();
        assert!(scan().finish(|| false).is_none());
        assert!(!root.join("cache/metadata.json").exists());
        let first = scan();
        assert!(first.library.tracks[0].pending);
        assert!(!first.library.tracks[1].pending);
        assert!(
            first
                .finish(|| true)
                .unwrap()
                .tracks
                .iter()
                .all(|t| !t.pending)
        );
        let warm = scan();
        assert!(!warm.dirty);
        assert!(warm.library.tracks.iter().all(|t| !t.pending));
        fs::write(&a, [1]).unwrap();
        assert!(scan().library.tracks[0].pending);
        fs::write(root.join("cache/metadata.json"), b"invalid").unwrap();
        assert!(scan().library.tracks[0].pending);
        fs::remove_file(&b).unwrap();
        let refreshed = scan();
        assert_eq!(refreshed.library.tracks.len(), 1);
        assert!(!refreshed.library.tracks[0].pending);
    }
    #[test]
    fn scan_order_and_local_precedence() {
        let dir = tempfile::tempdir().unwrap();
        let root = dir.path();
        for d in ["cover", "legacy/lyrics", "lyrics"] {
            fs::create_dir_all(root.join(d)).unwrap()
        }
        for name in [
            "B.mp3",
            "A - Track.v2.FLAC",
            "notes.txt",
            "cover/Track.v2.JPG",
            "cover/background.png",
            "lyrics/A-Track.v2.LRC",
            "legacy/lyrics/A-Track.v2.lrc",
        ] {
            fs::write(root.join(name), []).unwrap();
        }
        let lib = scan_with(root, None, &root.join("legacy"), root)
            .unwrap()
            .library;
        assert_eq!(lib.tracks.len(), 2);
        let t = &lib.tracks[0];
        assert_eq!(t.meta.artist, "A");
        assert_eq!(t.meta.title, "Track.v2");
        assert_eq!(t.quality, "无损");
        assert!(lib.background.is_some() && t.cover.is_some());
        assert_eq!(
            t.lyric.as_ref().unwrap(),
            &root.join("lyrics/A-Track.v2.LRC")
        );
    }
    #[test]
    fn path_cache_precedes_old_key() {
        let dir = tempfile::tempdir().unwrap();
        let p = dir.path().join("lyrics.db");
        let conn = Connection::open(&p).unwrap();
        conn.execute_batch("CREATE TABLE lyrics(filename TEXT,content TEXT);INSERT INTO lyrics VALUES('sample.lrc','old'),('D:/m/sample.mp3','new');").unwrap();
        assert_eq!(cached(&p, Path::new(r"D:\m\sample.mp3")).unwrap(), "new");
        assert_eq!(cached(&p, Path::new("E:/m/sample.mp3")).unwrap(), "old");
    }
}
