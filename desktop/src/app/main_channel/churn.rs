//! FEN-693: what a busy board sends the shown channel, for checking that the
//! list holds still under it (`churn:<secs>` shot request, preview only).
//! Every 250 ms the running threads report output (their `updated` moves and
//! the Sessions list is read again, as `request_list` does); every 1.5 s the
//! owner agent starts or stops working; every 3 s a thread's status line
//! comes in. Each tick logs the list's offset, so a jump shows in the log as
//! well as in shots taken meanwhile.
use super::*;

const TICK: Duration = Duration::from_millis(250);

pub(in crate::app) fn run(secs: f32, window: &mut Window, cx: &mut Context<FennecWindow>) -> Task<()> {
    cx.spawn_in(window, async move |this, cx| {
        let end = std::time::Instant::now() + Duration::from_secs_f32(secs);
        let mut tick = 0u64;
        while std::time::Instant::now() < end {
            tick += 1;
            let alive = this.update(cx, |app, cx| {
                let Some(project) = app.main.project.clone() else { return };
                let now = chrono::Utc::now();
                if let Some(list) = app.requests.get_mut(&project) {
                    let running: Vec<usize> =
                        list.iter().enumerate().filter(|(_, r)| r.status == "working").map(|(i, _)| i).collect();
                    // One running thread reports output each tick, in turn.
                    if let Some(&i) = running.get(tick as usize % running.len().max(1)) {
                        list[i].updated = now.to_rfc3339();
                    }
                    super::super::request_list::sort(list);
                }
                cx.notify();
                let mut read = board::MainChannel {
                    next: app.main.channel.next,
                    handled: app.main.channel.handled,
                    working: app.main.channel.working,
                    ..Default::default()
                };
                let mut changed = false;
                if tick % 6 == 0 {
                    read.working = !read.working;
                    changed = true;
                }
                if tick % 12 == 0 {
                    let number = app
                        .requests
                        .get(&project)
                        .and_then(|list| list.iter().filter(|r| r.status == "working").nth((tick / 12) as usize % 3))
                        .map_or(1, |r| r.number);
                    let id = app.main.channel.next.max(app.main.channel.last_id() + 1);
                    read.messages.push(board::MainMessage {
                        id,
                        system: true,
                        author: "system".into(),
                        at: now.to_rfc3339(),
                        body: format!("FEN-{number}"),
                        event: Some(board::MainEvent { number, status: "working".into(), title: format!("FEN-{number}"), ..Default::default() }),
                        ..Default::default()
                    });
                    read.next = id + 1;
                    changed = true;
                }
                if changed {
                    app.show_main(read, true, cx);
                }
                let (y, max) = (app.main.scroll.offset().y, app.main.scroll.max_offset().y);
                eprintln!("FEN693 churn tick {tick}: from bottom {:.1} offset {:.1} max {:.1}", f32::from(y + max), f32::from(y), f32::from(max));
            });
            if alive.is_err() {
                return;
            }
            cx.background_executor().timer(TICK).await;
        }
    })
}
