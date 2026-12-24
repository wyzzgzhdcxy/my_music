use crate::{
    app::{AppView, Picker},
    services::audio::BANDS,
    ui::*,
};
use gpui_kit::{assets::IconName as I, prelude::FluentBuilder as _, *};

fn glow(color: u32) -> BoxShadow {
    BoxShadow {
        color: rgba(color).into(),
        offset: point(px(0.), px(0.)),
        blur_radius: px(90.),
        spread_radius: px(16.),
        inset: false,
    }
}

impl AppView {
    pub fn welcome(&self, w: &Window, cx: &Context<Self>) -> Stateful<Div> {
        let compact = w.viewport_size().height < px(440.);
        let empty = self.state.folder.is_some() && !self.scanning;
        let label = if self.scanning {
            "正在扫描音乐目录…"
        } else if empty {
            "重新选择音乐目录"
        } else {
            "选择音乐目录"
        };
        let size = if compact { 64. } else { 146. };
        let disc = center()
            .relative()
            .size(px(size))
            .rounded_full()
            .bg(rgb(0x101928))
            .shadow(vec![glow(0x3070bc4c)])
            .children((0..8).map(|i| {
                div()
                    .absolute()
                    .size(px(size - i as f32 * size * 0.064))
                    .rounded_full()
                    .border_1()
                    .border_color(rgba(0x90c8ff17))
            }))
            .child(
                center()
                    .size(px(size * 0.49))
                    .rounded_full()
                    .bg(rgb(0x89c5ff))
                    .text_color(rgb(0x0b1f39))
                    .child(icon(I::Music2, size * 0.25)),
            );
        col()
            .id("setup")
            .flex_1()
            .min_h_0()
            .items_center()
            .justify_center()
            .gap(px(if compact { 10. } else { 22. }))
            .cursor_pointer()
            .on_click(cx.listener(|this, _, w, cx| this.pick(Picker::Folder, w, cx)))
            .child(disc)
            .child(
                center()
                    .gap_2()
                    .bg(rgb(0x193350))
                    .rounded_full()
                    .px_5()
                    .py_2()
                    .text_color(rgb(0xc4e1ff))
                    .hover(|d| d.bg(rgb(0x23456a)))
                    .child(icon(I::FolderOpen, 17.))
                    .child(label),
            )
            .when(!compact, |d| {
                d.child(
                    div()
                        .text_size(px(13.))
                        .text_color(rgb(0x8293aa))
                        .child(if empty {
                            "没有找到歌曲，请选择包含音频文件的目录"
                        } else {
                            "自动匹配本地封面与歌词"
                        }),
                )
            })
    }
    pub fn player_page(&self, small: bool, w: &Window, cx: &Context<Self>) -> Div {
        let width = f32::from(w.viewport_size().width);
        let height = f32::from(w.viewport_size().height) - 124.;
        let colors = self.state.theme.colors;
        let diameter = (width * 0.38).min(height * 0.86);
        let scale = (width / 924.).clamp(0.85, 1.25);
        let active = self.lyrics.active(self.state.position);
        let n =
            ((height - 90. - if small { 0. } else { 82. }) / (30. * scale)).clamp(2., 8.) as usize;
        let start = active
            .unwrap_or(0)
            .saturating_sub(n / 3)
            .min(self.lyrics.lines.len().saturating_sub(n));
        let timed = self.lyrics.timed;
        let mut lines = col()
            .id("lyrics")
            .min_h_0()
            .flex_1()
            .w_full()
            .overflow_hidden()
            .when(!timed, |d| d.overflow_y_scroll())
            .when(small, |d| d.items_center());
        if self.lyrics.lines.is_empty() {
            lines = lines.child(
                div()
                    .text_size(px(17.))
                    .text_color(rgba(colors[6]))
                    .child("暂无歌词"),
            )
        }
        for (i, (t, line)) in self
            .lyrics
            .lines
            .iter()
            .enumerate()
            .skip(start)
            .take(if timed { n } else { usize::MAX })
        {
            let current = active == Some(i);
            let pos = *t;
            let size = if current { 21. } else { 16. };
            lines = lines.child(
                div()
                    .id(("line", i))
                    .w_full()
                    .flex_shrink_0()
                    .truncate()
                    .text_color(rgba(if current { colors[3] } else { colors[6] }))
                    .text_size(px(size * scale))
                    .line_height(px(30. * scale))
                    .font_weight(FontWeight::SEMIBOLD)
                    .when(small, |d| d.text_center())
                    .when(timed, |d| {
                        d.cursor_pointer()
                            .hover(|d| d.text_color(rgba(colors[3])))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.seek(pos, cx);
                                cx.notify()
                            }))
                    })
                    .child(line.clone()),
            );
        }
        let mut page = row().flex_1().min_h_0().overflow_hidden();
        if !small {
            page = page.child(
                row().w(relative(0.485)).pl(px(width * 0.025)).child(
                    div()
                        .size(px(diameter))
                        .rounded_full()
                        .shadow(vec![glow(0x7b41904a)])
                        .child(
                            img(self.cover.clone().unwrap_or_else(|| self.fallback.clone()))
                                .size_full()
                                .object_fit(ObjectFit::Cover)
                                .rounded_full(),
                        ),
                ),
            )
        }
        let peak_height = (height * 0.18).clamp(20., 100.);
        let spectrum = div()
            .flex()
            .items_end()
            .w(relative(0.66))
            .h(px(peak_height))
            .gap(px(3. * scale))
            .children((0..BANDS).map(|i| {
                let v = self
                    .player
                    .as_ref()
                    .filter(|_| self.playing)
                    .map_or(0., |p| p.bars[i]);
                div()
                    .flex_1()
                    .rounded(px(2.))
                    .h(px((v * peak_height).max(4.)))
                    .bg(rgba(colors[2]))
            }));
        page.child(
            col()
                .flex_1()
                .min_w_0()
                .h_full()
                .pt(px(height * 0.095))
                .pb_2()
                .pr_5()
                .gap_4()
                .when(small, |d| d.pl_5().items_center())
                .child(
                    div()
                        .w_full()
                        .truncate()
                        .text_size(px(if small { 22. } else { 28. * scale }))
                        .font_weight(FontWeight::BOLD)
                        .text_color(rgba(colors[4]))
                        .when(small, |d| d.text_center())
                        .child(self.title()),
                )
                .child(lines)
                .when(!small, |d| d.child(spectrum)),
        )
    }
}
