use crate::app::{AppView, Drag};
use gpui_kit::{
    assets::IconName as I,
    component::{Icon, Sizable, tooltip::Tooltip},
    *,
};
use std::{cell::Cell, rc::Rc};

pub fn row() -> Div {
    div().flex().items_center()
}
pub fn col() -> Div {
    div().flex().flex_col()
}
pub fn center() -> Div {
    row().justify_center()
}
pub fn time(value: f32) -> String {
    let s = value as u64;
    format!("{}:{:02}", s / 60, s % 60)
}
pub fn icon(name: I, n: f32) -> Icon {
    Icon::from(name).with_size(px(n))
}
pub fn button(
    id: &'static str,
    name: I,
    tip: &'static str,
    action: impl Fn(&mut AppView, &mut Window, &mut Context<AppView>) + 'static,
    cx: &Context<AppView>,
) -> Stateful<Div> {
    center()
        .id(id)
        .size(px(34.))
        .flex_shrink_0()
        .rounded(px(8.))
        .cursor_pointer()
        .hover(|d| {
            if id == "close" {
                d.bg(rgb(0xc8384b)).text_color(rgb(0xffffff))
            } else {
                d.bg(rgba(0xffffff1c))
            }
        })
        .active(|d| d.bg(rgba(0xffffff30)))
        .tooltip(move |w, cx| Tooltip::new(tip).build(w, cx))
        .on_click(cx.listener(move |this, _, w, cx| {
            action(this, w, cx);
            cx.notify()
        }))
        .child(icon(name, 18.))
}
impl AppView {
    pub fn bar(&self, kind: Drag, cx: &Context<Self>) -> Stateful<Div> {
        let area = Rc::new(Cell::new(Bounds::default()));
        let store = area.clone();
        let volume = matches!(kind, Drag::Volume);
        let fraction = if volume {
            self.volume()
        } else if self.duration > 0. {
            self.preview.unwrap_or(self.state.position) / self.duration
        } else {
            0.
        }
        .clamp(0., 1.);
        let h = if volume { 4. } else { 7. };
        let r = if volume { 5. } else { 8. };
        let color = rgba(self.state.theme.colors[1]);
        row()
            .id(if volume { "volume" } else { "progress" })
            .relative()
            .h(px(26.))
            .cursor_pointer()
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(move |this, e: &MouseDownEvent, w, cx| {
                    this.focus.focus(w, cx);
                    this.drag = Some((kind, area.get()));
                    this.drag_to(e.position.x);
                    cx.notify()
                }),
            )
            .child(
                canvas(move |b, _, _| store.set(b), |_, _, _, _| ())
                    .absolute()
                    .size_full(),
            )
            .child(
                div()
                    .relative()
                    .w_full()
                    .h(px(h))
                    .rounded_full()
                    .bg(rgba(0xffffff24))
                    .child(
                        div()
                            .h_full()
                            .w(relative(fraction))
                            .rounded_full()
                            .bg(color),
                    )
                    .child(
                        div()
                            .absolute()
                            .top(px(h / 2. - r))
                            .left(relative(fraction))
                            .ml(px(-r))
                            .size(px(2. * r))
                            .rounded_full()
                            .bg(color)
                            .shadow_md(),
                    ),
            )
    }
    pub fn drag_to(&mut self, x: Pixels) {
        if let Some((kind, bounds)) = self.drag {
            let value = ((x - bounds.origin.x) / bounds.size.width.max(px(1.))).clamp(0., 1.);
            match kind {
                Drag::Time => self.preview = Some(value * self.duration),
                Drag::Volume => self.adjust(Some(value)),
            }
        }
    }
    pub fn end_drag(&mut self, e: &MouseUpEvent, _: &mut Window, cx: &mut Context<Self>) {
        if self.drag.is_some() {
            self.drag_to(e.position.x);
            self.drag = None;
            if let Some(pos) = self.preview.take() {
                self.seek(pos, cx)
            }
            cx.notify()
        }
    }
}
