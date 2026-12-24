#[derive(Default)]
pub struct Lyrics {
    pub lines: Vec<(f32, String)>,
    pub timed: bool,
}

fn stamp(s: &str) -> Option<f32> {
    let (m, s) = s.split_once(':')?;
    let s = s.replace(':', ".").parse::<f32>().ok()?;
    if !(0.0..60.).contains(&s) {
        return None;
    }
    Some(m.parse::<u32>().ok()? as f32 * 60. + s)
}

impl Lyrics {
    pub fn parse(text: &str) -> Self {
        let mut result = Self::default();
        let mut plain = Vec::new();
        let mut offset = 0.;
        for line in text.trim_start_matches('\u{feff}').lines() {
            let mut line = line.trim();
            let mut times = Vec::new();
            while let Some((tag, tail)) = line.strip_prefix('[').and_then(|s| s.split_once(']')) {
                if let Some(t) = stamp(tag) {
                    times.push(t)
                } else if let Some(v) = tag.strip_prefix("offset:") {
                    offset = v.trim().parse::<i32>().unwrap_or_default() as f32 / 1000.;
                }
                line = tail.trim();
            }
            if line.is_empty() {
                continue;
            }
            if times.is_empty() {
                plain.push((0., line.to_string()))
            }
            for time in times {
                result.lines.push((time, line.to_string()))
            }
        }
        if result.lines.is_empty() {
            result.lines = plain;
            return result;
        }
        result.timed = true;
        result.lines.sort_by(|a, b| a.0.total_cmp(&b.0));
        for (time, _) in &mut result.lines {
            *time = (*time - offset).max(0.)
        }
        result
    }
    pub fn active(&self, position: f32) -> Option<usize> {
        if !self.timed {
            return None;
        }
        self.lines
            .partition_point(|(t, _)| *t <= position)
            .checked_sub(1)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn multiple_stamps_and_offset() {
        let l =
            Lyrics::parse("\u{feff}[ar:test]\n[00:02.50][00:01:25]A\n[00:03.000]B\n[offset:250]");
        assert_eq!(l.active(0.99), None);
        assert_eq!(l.active(1.), Some(0));
        assert_eq!(l.active(2.26), Some(1));
        assert_eq!(l.active(2.75), Some(2));
        assert_eq!(l.lines[1].1, "A");
    }
    #[test]
    fn untimed_text() {
        let l = Lyrics::parse("[ti:test]\nA\nB");
        assert_eq!(l.lines.len(), 2);
        assert_eq!(l.active(99.), None);
    }
}
