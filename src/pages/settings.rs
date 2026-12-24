use crate::{
    app::{AppView, Picker, View},
    core::{
        config::{Theme, home},
        native,
    },
    ui::*,
};
use gpui_kit::{assets::IconName as I, prelude::FluentBuilder as _, *};

fn item(
    id: &'static str,
    name: I,
    label: &'static str,
    checked: bool,
    action: impl Fn(&mut AppView, &mut Window, &mut Context<AppView>) + 'static,
    cx: &Context<AppView>,
) -> Stateful<Div> {
    row()
        .id(id)
        .gap_2()
        .px_2()
        .h(px(28.))
        .flex_shrink_0()
        .rounded(px(6.))
        .cursor_pointer()
        .hover(|d| d.bg(rgba(0xffffff13)))
        .on_click(cx.listener(move |this, _, w, cx| {
            action(this, w, cx);
            cx.notify()
        }))
        .child(div().text_color(rgb(0x98bce3)).child(icon(name, 15.)))
        .child(div().flex_1().child(label))
        .when(checked, |d| {
            d.child(div().text_color(rgb(0x8bceff)).child(icon(I::Check, 16.)))
        })
}
fn divider() -> Div {
    div().my_1().flex_shrink_0().h(px(1.)).bg(rgba(0xffffff18))
}
impl AppView {
    pub fn settings(&self, w: &Window, cx: &Context<Self>) -> Stateful<Div> {
        let small = self.view == View::Small;
        let labels = ["背景", "按钮", "音浪", "歌词高亮", "歌名", "标题栏", "歌词"];
        let mut colors = div().flex().flex_wrap().w_full().flex_shrink_0();
        for (i, label) in labels.into_iter().enumerate() {
            let color = self.state.theme.colors[i];
            colors = colors.child(
                row()
                    .id(("color", i))
                    .w(relative(0.5))
                    .cursor_pointer()
                    .rounded(px(5.))
                    .gap_2()
                    .h(px(28.))
                    .pl_2()
                    .hover(|d| d.bg(rgba(0xffffff13)))
                    .on_click(cx.listener(move |this, _, w, cx| this.color(i, w, cx)))
                    .child(
                        div()
                            .size(px(14.))
                            .border_1()
                            .border_color(rgba(0xffffff48))
                            .rounded(px(4.))
                            .bg(rgba(color)),
                    )
                    .child(label),
            );
        }
        col()
            .id("settings")
            .absolute()
            .right(px(7.))
            .top(px(38.))
            .w(px(276.))
            .max_h(w.viewport_size().height - px(46.))
            .occlude()
            .overflow_y_scroll()
            .bg(rgb(0x141c2b))
            .rounded(px(12.))
            .border_1()
            .border_color(rgb(0x303c50))
            .p_2()
            .text_size(px(13.))
            .text_color(rgb(0xdfe9f7))
            .shadow_lg()
            .child(
                row()
                    .gap_2()
                    .flex_shrink_0()
                    .h(px(28.))
                    .px_2()
                    .font_weight(FontWeight::BOLD)
                    .child(icon(I::Palette, 16.))
                    .child("设置"),
            )
            .child(item(
                "dir",
                I::FolderOpen,
                "选择音乐目录",
                false,
                |this, w, cx| this.pick(Picker::Folder, w, cx),
                cx,
            ))
            .child(item(
                "image",
                I::Image,
                "选择背景图片",
                false,
                |this, w, cx| this.pick(Picker::Background, w, cx),
                cx,
            ))
            .child(item(
                "bg",
                I::Images,
                "显示背景图片",
                self.state.theme.enabled,
                |this, _, _| this.state.theme.enabled = !this.state.theme.enabled,
                cx,
            ))
            .child(item(
                "art",
                I::Cloud,
                "联网匹配封面与歌词",
                self.state.online_metadata,
                |this, _, cx| {
                    this.state.online_metadata = !this.state.online_metadata;
                    this.load_details(cx)
                },
                cx,
            ))
            .child(divider())
            .child(colors)
            .child(divider())
            .child(
                row()
                    .flex_shrink_0()
                    .child(
                        item(
                            "import",
                            I::Download,
                            "加载主题",
                            false,
                            |this, w, cx| this.pick(Picker::Import, w, cx),
                            cx,
                        )
                        .flex_1(),
                    )
                    .child(
                        item(
                            "export",
                            I::Upload,
                            "导出主题",
                            false,
                            |this, w, cx| this.pick(Picker::Export, w, cx),
                            cx,
                        )
                        .flex_1(),
                    ),
            )
            .child(item(
                "reset",
                I::RefreshCw,
                "恢复默认主题",
                false,
                |this, _, _| this.state.theme = Theme::default(),
                cx,
            ))
            .child(divider())
            .child(item(
                "small",
                I::Monitor,
                if small {
                    "退出小屏"
                } else {
                    "小屏模式"
                },
                small,
                move |this, w, _| this.switch(if small { View::Full } else { View::Small }, w),
                cx,
            ))
            .when(!small, |d| {
                d.child(item(
                    "mini",
                    I::PictureInPicture2,
                    "迷你模式",
                    false,
                    |this, w, _| this.switch(View::Mini, w),
                    cx,
                ))
            })
            .child(item(
                "pin",
                I::Pin,
                "窗口置顶",
                self.state.pinned,
                |this, w, _| {
                    this.state.pinned = !this.state.pinned;
                    native::pin(w, this.state.pinned)
                },
                cx,
            ))
            .child(divider())
            .child(item(
                "cache",
                I::Folder,
                "打开缓存文件夹",
                false,
                |this, _, cx| {
                    if let Err(e) = std::fs::create_dir_all(home()) {
                        this.notify(e.to_string())
                    } else {
                        cx.open_with_system(&home())
                    }
                },
                cx,
            ))
            .child(item(
                "clear",
                I::Trash,
                if self.confirm_clear {
                    "再次点击确认清空"
                } else {
                    "清空 GPUI 封面与歌词缓存"
                },
                false,
                |this, _, cx| this.clear(cx),
                cx,
            ))
    }
}
