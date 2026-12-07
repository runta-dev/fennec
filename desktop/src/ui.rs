//! Fennec's look in GPUI: the panel's tokens (native/macos/UI/panel.css),
//! embedded assets and the few shared pieces the window draws with.

use gpui::*;
use std::borrow::Cow;

/// A theme color (settings.rs): Fennec's `f_*` tokens, Herdr's chrome, the accents.
pub fn c(name: &str) -> Hsla {
    crate::settings::color(name)
}

/// FEN-273: separators are hairlines, like WeChat's: one device pixel on
/// Retina (0.5pt) in the faint `f_sep` color. Use these for divider lines
/// only; outlined fields and cards keep `f_line` / `f_field` at 1pt.
pub const HAIRLINE: f32 = 0.5;

pub trait Hairline: Styled + Sized {
    fn sep_t(self) -> Self {
        self.border_t(px(HAIRLINE)).border_color(c("f_sep"))
    }
    fn sep_b(self) -> Self {
        self.border_b(px(HAIRLINE)).border_color(c("f_sep"))
    }
    fn sep_l(self) -> Self {
        self.border_l(px(HAIRLINE)).border_color(c("f_sep"))
    }
    fn sep_r(self) -> Self {
        self.border_r(px(HAIRLINE)).border_color(c("f_sep"))
    }
}

impl<T: Styled> Hairline for T {}

/// Keep rich-text surfaces in sync with Fennec's palette on every render.
pub fn markdown_style() -> gpui_base::text::TextViewStyle {
    let mut code_block = StyleRefinement::default()
        .rounded(px(12.0))
        .border_0();
    code_block.overflow.x = Some(Overflow::Scroll);
    gpui_base::text::TextViewStyle::default()
        .with_dark(crate::settings::get().dark)
        .with_foreground(c("f_text"))
        .with_muted_foreground(c("f_muted"))
        .with_link(c("f_text"))
        .with_border(c("f_line"))
        .with_selection(c("f_text").opacity(0.2))
        .with_code_background(c("f_line"))
        .with_code_block(code_block)
        // A table body otherwise fills with gpui-kit's theme `surface`, which
        // Fennec never sets, so it stayed white in dark mode (THI-129). Let it
        // sit on whatever the text is drawn on, like paragraphs do.
        .with_table(StyleRefinement::default().bg(gpui::transparent_black()))
        .with_inline_code(HighlightStyle {
            color: Some(c("f_text")),
            background_color: Some(c("f_line")),
            ..Default::default()
        })
}

pub struct Assets;

pub(crate) const FILES: &[(&str, &[u8])] = &[
    ("icons/media-play.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M7 4.5a1 1 0 0 1 1.5-.86l13 7.5a1 1 0 0 1 0 1.72l-13 7.5A1 1 0 0 1 7 19.5Z" fill="#000"/></svg>"##),
    ("icons/media-pause.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="#000"><rect x="6" y="4" width="4" height="16" rx="1"/><rect x="14" y="4" width="4" height="16" rx="1"/></svg>"##),
    ("icons/archive-footer.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><rect x="3" y="3" width="18" height="4" rx="1"/><path d="M5 7v13a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V7M10 12h4"/></g></svg>"##),
    ("icons/archive.svg", include_bytes!("../assets/icons/archive.svg")),
    ("icons/context-rename.svg", include_bytes!("../assets/icons/context-rename.svg")),
    ("icons/key-return.svg", include_bytes!("../assets/icons/key-return.svg")),
    ("icons/key-shift.svg", include_bytes!("../assets/icons/key-shift.svg")),
    ("programs/activity-spinner.svg", include_bytes!("../assets/programs/activity-spinner.svg")),
    ("programs/LICENSE-LobeHub.txt", include_bytes!("../assets/programs/LICENSE-LobeHub.txt")),
    ("programs/LICENSE-Lucide.txt", include_bytes!("../assets/programs/LICENSE-Lucide.txt")),
    ("programs/LICENSE-oh-my-pi.txt", include_bytes!("../assets/programs/LICENSE-oh-my-pi.txt")),
    ("programs/LICENSES.md", include_bytes!("../assets/programs/LICENSES.md")),
    ("programs/agent.svg", include_bytes!("../assets/programs/agent.svg")),
    ("programs/amp.svg", include_bytes!("../assets/programs/amp.svg")),
    ("programs/ansible.svg", include_bytes!("../assets/programs/ansible.svg")),
    ("programs/antigravity.svg", include_bytes!("../assets/programs/antigravity.svg")),
    ("programs/apt.svg", include_bytes!("../assets/programs/apt.svg")),
    ("programs/astro.svg", include_bytes!("../assets/programs/astro.svg")),
    ("programs/biome.svg", include_bytes!("../assets/programs/biome.svg")),
    ("programs/boldcreate.svg", include_bytes!("../assets/programs/boldcreate.svg")),
    ("programs/brew.svg", include_bytes!("../assets/programs/brew.svg")),
    ("programs/bun.svg", include_bytes!("../assets/programs/bun.svg")),
    ("programs/caddy.svg", include_bytes!("../assets/programs/caddy.svg")),
    ("programs/cargo.svg", include_bytes!("../assets/programs/cargo.svg")),
    ("programs/claude.svg", include_bytes!("../assets/programs/claude.svg")),
    ("programs/cmake.svg", include_bytes!("../assets/programs/cmake.svg")),
    ("programs/codex.svg", include_bytes!("../assets/programs/codex.svg")),
    ("programs/command-code.svg", include_bytes!("../assets/programs/command-code.svg")),
    ("programs/composer.svg", include_bytes!("../assets/programs/composer.svg")),
    ("programs/copilot.svg", include_bytes!("../assets/programs/copilot.svg")),
    ("programs/crush.svg", include_bytes!("../assets/programs/crush.svg")),
    ("programs/curl.svg", include_bytes!("../assets/programs/curl.svg")),
    ("programs/cursor.svg", include_bytes!("../assets/programs/cursor.svg")),
    ("programs/dart.svg", include_bytes!("../assets/programs/dart.svg")),
    ("programs/deno.svg", include_bytes!("../assets/programs/deno.svg")),
    ("programs/django-admin.svg", include_bytes!("../assets/programs/django-admin.svg")),
    ("programs/dnf.svg", include_bytes!("../assets/programs/dnf.svg")),
    ("programs/docker.svg", include_bytes!("../assets/programs/docker.svg")),
    ("programs/dotnet.svg", include_bytes!("../assets/programs/dotnet.svg")),
    ("programs/dsh-tui.svg", include_bytes!("../assets/programs/dsh-tui.svg")),
    ("programs/electron.svg", include_bytes!("../assets/programs/electron.svg")),
    ("programs/emacs.svg", include_bytes!("../assets/programs/emacs.svg")),
    ("programs/empryo.svg", include_bytes!("../assets/programs/empryo.svg")),
    ("programs/erl.svg", include_bytes!("../assets/programs/erl.svg")),
    ("programs/esbuild.svg", include_bytes!("../assets/programs/esbuild.svg")),
    ("programs/eslint.svg", include_bytes!("../assets/programs/eslint.svg")),
    ("programs/expo.svg", include_bytes!("../assets/programs/expo.svg")),
    ("programs/fastapi.svg", include_bytes!("../assets/programs/fastapi.svg")),
    ("programs/ffmpeg.svg", include_bytes!("../assets/programs/ffmpeg.svg")),
    ("programs/flask.svg", include_bytes!("../assets/programs/flask.svg")),
    ("programs/flutter.svg", include_bytes!("../assets/programs/flutter.svg")),
    ("programs/fly.svg", include_bytes!("../assets/programs/fly.svg")),
    ("programs/gcloud.svg", include_bytes!("../assets/programs/gcloud.svg")),
    ("programs/gemini.svg", include_bytes!("../assets/programs/gemini.svg")),
    ("programs/gh.svg", include_bytes!("../assets/programs/gh.svg")),
    ("programs/ghci.svg", include_bytes!("../assets/programs/ghci.svg")),
    ("programs/git.svg", include_bytes!("../assets/programs/git.svg")),
    ("programs/glab.svg", include_bytes!("../assets/programs/glab.svg")),
    ("programs/go.svg", include_bytes!("../assets/programs/go.svg")),
    ("programs/goose.svg", include_bytes!("../assets/programs/goose.svg")),
    ("programs/gradle.svg", include_bytes!("../assets/programs/gradle.svg")),
    ("programs/grok.svg", include_bytes!("../assets/programs/grok.svg")),
    ("programs/helm.svg", include_bytes!("../assets/programs/helm.svg")),
    ("programs/hermes.svg", include_bytes!("../assets/programs/hermes.svg")),
    ("programs/htop.svg", include_bytes!("../assets/programs/htop.svg")),
    ("programs/hx.svg", include_bytes!("../assets/programs/hx.svg")),
    ("programs/iex.svg", include_bytes!("../assets/programs/iex.svg")),
    ("programs/java.svg", include_bytes!("../assets/programs/java.svg")),
    ("programs/jest.svg", include_bytes!("../assets/programs/jest.svg")),
    ("programs/julia.svg", include_bytes!("../assets/programs/julia.svg")),
    ("programs/jupyter.svg", include_bytes!("../assets/programs/jupyter.svg")),
    ("programs/kimi.svg", include_bytes!("../assets/programs/kimi.svg")),
    ("programs/kiro.svg", include_bytes!("../assets/programs/kiro.svg")),
    ("programs/kotlin.svg", include_bytes!("../assets/programs/kotlin.svg")),
    ("programs/kubectl.svg", include_bytes!("../assets/programs/kubectl.svg")),
    ("programs/lazygit.svg", include_bytes!("../assets/programs/lazygit.svg")),
    ("programs/less.svg", include_bytes!("../assets/programs/less.svg")),
    ("programs/lua.svg", include_bytes!("../assets/programs/lua.svg")),
    ("programs/make.svg", include_bytes!("../assets/programs/make.svg")),
    ("programs/mastracode.svg", include_bytes!("../assets/programs/mastracode.svg")),
    ("programs/mongosh.svg", include_bytes!("../assets/programs/mongosh.svg")),
    ("programs/muse.svg", include_bytes!("../assets/programs/muse.svg")),
    ("programs/mvn.svg", include_bytes!("../assets/programs/mvn.svg")),
    ("programs/mysql.svg", include_bytes!("../assets/programs/mysql.svg")),
    ("programs/nano.svg", include_bytes!("../assets/programs/nano.svg")),
    ("programs/netlify.svg", include_bytes!("../assets/programs/netlify.svg")),
    ("programs/next.svg", include_bytes!("../assets/programs/next.svg")),
    ("programs/nginx.svg", include_bytes!("../assets/programs/nginx.svg")),
    ("programs/nix.svg", include_bytes!("../assets/programs/nix.svg")),
    ("programs/node.svg", include_bytes!("../assets/programs/node.svg")),
    ("programs/npm.svg", include_bytes!("../assets/programs/npm.svg")),
    ("programs/nuxt.svg", include_bytes!("../assets/programs/nuxt.svg")),
    ("programs/nvim.svg", include_bytes!("../assets/programs/nvim.svg")),
    ("programs/ocaml.svg", include_bytes!("../assets/programs/ocaml.svg")),
    ("programs/ollama.svg", include_bytes!("../assets/programs/ollama.svg")),
    ("programs/omp.svg", include_bytes!("../assets/programs/omp.svg")),
    ("programs/opencode.svg", include_bytes!("../assets/programs/opencode.svg")),
    ("programs/pacman.svg", include_bytes!("../assets/programs/pacman.svg")),
    ("programs/perl.svg", include_bytes!("../assets/programs/perl.svg")),
    ("programs/php.svg", include_bytes!("../assets/programs/php.svg")),
    ("programs/pi.svg", include_bytes!("../assets/programs/pi.svg")),
    ("programs/pig.svg", include_bytes!("../assets/programs/pig.svg")),
    ("programs/pnpm.svg", include_bytes!("../assets/programs/pnpm.svg")),
    ("programs/podman.svg", include_bytes!("../assets/programs/podman.svg")),
    ("programs/poetry.svg", include_bytes!("../assets/programs/poetry.svg")),
    ("programs/prettier.svg", include_bytes!("../assets/programs/prettier.svg")),
    ("programs/prime-agent.svg", include_bytes!("../assets/programs/prime-agent.svg")),
    ("programs/prisma.svg", include_bytes!("../assets/programs/prisma.svg")),
    ("programs/program.svg", include_bytes!("../assets/programs/program.svg")),
    ("programs/psql.svg", include_bytes!("../assets/programs/psql.svg")),
    ("programs/pytest.svg", include_bytes!("../assets/programs/pytest.svg")),
    ("programs/python.svg", include_bytes!("../assets/programs/python.svg")),
    ("programs/qoder.svg", include_bytes!("../assets/programs/qoder.svg")),
    ("programs/r.svg", include_bytes!("../assets/programs/r.svg")),
    ("programs/redis-cli.svg", include_bytes!("../assets/programs/redis-cli.svg")),
    ("programs/rg.svg", include_bytes!("../assets/programs/rg.svg")),
    ("programs/ruby.svg", include_bytes!("../assets/programs/ruby.svg")),
    ("programs/ruff.svg", include_bytes!("../assets/programs/ruff.svg")),
    ("programs/scala.svg", include_bytes!("../assets/programs/scala.svg")),
    ("programs/shell.svg", include_bytes!("../assets/programs/shell.svg")),
    ("programs/sqlite3.svg", include_bytes!("../assets/programs/sqlite3.svg")),
    ("programs/ssh.svg", include_bytes!("../assets/programs/ssh.svg")),
    ("programs/supabase.svg", include_bytes!("../assets/programs/supabase.svg")),
    ("programs/swift.svg", include_bytes!("../assets/programs/swift.svg")),
    ("programs/swival.svg", include_bytes!("../assets/programs/swival.svg")),
    ("programs/tauri.svg", include_bytes!("../assets/programs/tauri.svg")),
    ("programs/terraform.svg", include_bytes!("../assets/programs/terraform.svg")),
    ("programs/tmux.svg", include_bytes!("../assets/programs/tmux.svg")),
    ("programs/tsc.svg", include_bytes!("../assets/programs/tsc.svg")),
    ("programs/turbo.svg", include_bytes!("../assets/programs/turbo.svg")),
    ("programs/uv.svg", include_bytes!("../assets/programs/uv.svg")),
    ("programs/vercel.svg", include_bytes!("../assets/programs/vercel.svg")),
    ("programs/vim.svg", include_bytes!("../assets/programs/vim.svg")),
    ("programs/vite.svg", include_bytes!("../assets/programs/vite.svg")),
    ("programs/vitest.svg", include_bytes!("../assets/programs/vitest.svg")),
    ("programs/webpack.svg", include_bytes!("../assets/programs/webpack.svg")),
    ("programs/wrangler.svg", include_bytes!("../assets/programs/wrangler.svg")),
    ("programs/yarn.svg", include_bytes!("../assets/programs/yarn.svg")),
    ("programs/zig.svg", include_bytes!("../assets/programs/zig.svg")),

    ("agents/xai.svg", include_bytes!("../assets/agents/xai.svg")),
    ("agents/cursor.svg", include_bytes!("../assets/agents/cursor.svg")),
    // FEN-472: Z.ai's mark for Usages (a plan, not an agent; the menu bar's).
    ("agents/zai.svg", include_bytes!("../assets/agents/zai.svg")),
    // FEN-472 (#882): Devin's mark for Usages (the menu bar's devin.svg).
    ("agents/devin.svg", include_bytes!("../assets/agents/devin.svg")),
    ("agents/opencode.svg", include_bytes!("../assets/agents/opencode.svg")),
    ("agents/pi.svg", include_bytes!("../assets/agents/pi.svg")),
    ("icons/trash.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8.5h5.8l.6-8.5"/></svg>"##),
    ("icons/plug.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8z"/></svg>"##),
    ("icons/discord.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="#000" d="M20.317 4.3698a19.7913 19.7913 0 00-4.8851-1.5152.0741.0741 0 00-.0785.0371c-.211.3753-.4447.8648-.6083 1.2495-1.8447-.2762-3.68-.2762-5.4868 0-.1636-.3933-.4058-.8742-.6177-1.2495a.077.077 0 00-.0785-.037 19.7363 19.7363 0 00-4.8852 1.515.0699.0699 0 00-.0321.0277C.5334 9.0458-.319 13.5799.0992 18.0578a.0824.0824 0 00.0312.0561c2.0528 1.5076 4.0413 2.4228 5.9929 3.0294a.0777.0777 0 00.0842-.0276c.4616-.6304.8731-1.2952 1.226-1.9942a.076.076 0 00-.0416-.1057c-.6528-.2476-1.2743-.5495-1.8722-.8923a.077.077 0 01-.0076-.1277c.1258-.0943.2517-.1923.3718-.2914a.0743.0743 0 01.0776-.0105c3.9278 1.7933 8.18 1.7933 12.0614 0a.0739.0739 0 01.0785.0095c.1202.099.246.1981.3728.2924a.077.077 0 01-.0066.1276 12.2986 12.2986 0 01-1.873.8914.0766.0766 0 00-.0407.1067c.3604.698.7719 1.3628 1.225 1.9932a.076.076 0 00.0842.0286c1.961-.6067 3.9495-1.5219 6.0023-3.0294a.077.077 0 00.0313-.0552c.5004-5.177-.8382-9.6739-3.5485-13.6604a.061.061 0 00-.0312-.0286zM8.02 15.3312c-1.1825 0-2.1569-1.0857-2.1569-2.419 0-1.3332.9555-2.4189 2.157-2.4189 1.2108 0 2.1757 1.0952 2.1568 2.419 0 1.3332-.9555 2.4189-2.1569 2.4189zm7.9748 0c-1.1825 0-2.1569-1.0857-2.1569-2.419 0-1.3332.9554-2.4189 2.1569-2.4189 1.2108 0 2.1757 1.0952 2.1568 2.419 0 1.3332-.946 2.4189-2.1568 2.4189Z"/></svg>"##),
    ("icons/x-logo.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="#000" d="M14.234 10.162 22.977 0h-2.072l-7.591 8.824L7.251 0H.258l9.168 13.343L.258 24H2.33l8.016-9.318L16.749 24h6.993zm-2.837 3.299-.929-1.329L3.076 1.56h3.182l5.965 8.532.929 1.329 7.754 11.09h-3.182z"/></svg>"##),
    ("brands/slack.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="#E01E5A" d="M5.042 15.165a2.528 2.528 0 0 1-2.52 2.523A2.528 2.528 0 0 1 0 15.165a2.527 2.527 0 0 1 2.522-2.52h2.52v2.52z"/><path fill="#E01E5A" d="M6.313 15.165a2.527 2.527 0 0 1 2.521-2.52 2.527 2.527 0 0 1 2.521 2.52v6.313A2.528 2.528 0 0 1 8.834 24a2.528 2.528 0 0 1-2.521-2.522v-6.313z"/><path fill="#36C5F0" d="M8.834 5.042a2.528 2.528 0 0 1-2.521-2.52A2.528 2.528 0 0 1 8.834 0a2.528 2.528 0 0 1 2.521 2.522v2.52H8.834z"/><path fill="#36C5F0" d="M8.834 6.313a2.528 2.528 0 0 1 2.521 2.521 2.528 2.528 0 0 1-2.521 2.521H2.522A2.528 2.528 0 0 1 0 8.834a2.528 2.528 0 0 1 2.522-2.521h6.312z"/><path fill="#2EB67D" d="M18.956 8.834a2.528 2.528 0 0 1 2.522-2.521A2.528 2.528 0 0 1 24 8.834a2.528 2.528 0 0 1-2.522 2.521h-2.522V8.834z"/><path fill="#2EB67D" d="M17.688 8.834a2.528 2.528 0 0 1-2.523 2.521 2.527 2.527 0 0 1-2.52-2.521V2.522A2.527 2.527 0 0 1 15.165 0a2.528 2.528 0 0 1 2.523 2.522v6.312z"/><path fill="#ECB22E" d="M15.165 18.956a2.528 2.528 0 0 1 2.523 2.522A2.528 2.528 0 0 1 15.165 24a2.527 2.527 0 0 1-2.52-2.522v-2.522h2.52z"/><path fill="#ECB22E" d="M15.165 17.688a2.527 2.527 0 0 1-2.52-2.523 2.526 2.526 0 0 1 2.52-2.52h6.313A2.527 2.527 0 0 1 24 15.165a2.528 2.528 0 0 1-2.522 2.523h-6.313z"/></svg>"##),
    ("icons/globe.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>"##),
    ("icons/hash.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9h16M4 15h16M10 3 8 21M16 3l-2 18"/></svg>"##),
    ("icons/sliders.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3 5h6M12 5h1M3 11h1M7 11h6"/><circle cx="10.5" cy="5" r="1.5"/><circle cx="5.5" cy="11" r="1.5"/></svg>"##),
    ("icons/bot.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="10" height="8" rx="2"/><path d="M8 2.5V5M6 9h.01M10 9h.01"/></svg>"##),
    // FEN-470 (#669): the empty Agenda's icon, a thin checklist (Lucide list-todo).
    ("icons/agenda.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="6" height="6" rx="1"/><path d="m3 17 2 2 4-4M13 6h8M13 12h8M13 18h8"/></svg>"##),
    // FEN-764: a list whose reads keep failing (Lucide cloud-off).
    ("icons/cloud-off.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="m2 2 20 20"/><path d="M5.782 5.782A7 7 0 0 0 9 19h8.5a4.5 4.5 0 0 0 1.307-.193"/><path d="M21.532 16.5A4.5 4.5 0 0 0 17.5 10h-1.79A7.008 7.008 0 0 0 10 5.07"/></g></svg>"##),
    ("icons/layers.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m8 2.5 5.5 3L8 8.5l-5.5-3Z"/><path d="m2.5 8.5 5.5 3 5.5-3M2.5 11l5.5 3 5.5-3"/></svg>"##),
    ("icons/copy.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.5"/><path d="M10.5 3.5V3A1.5 1.5 0 0 0 9 1.5H4A1.5 1.5 0 0 0 2.5 3v5A1.5 1.5 0 0 0 4 9.5h.5"/></svg>"##),
    // FEN-481: the chrome's icon buttons (book, gear, ×, search, plus,
    // sidebar, back/forward) are all Lucide on its 24 grid, scaled into 16
    // with the gear's 2.25 (= 1.5 here), so they share size and weight.
    ("icons/book.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M12 7v14"/><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"/></g></svg>"##),
    ("icons/back.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="m15 18-6-6 6-6"/></g></svg>"##),
    ("icons/arrow-left.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M13 8H3M7.5 3.5 3 8l4.5 4.5"/></svg>"##),
    ("icons/forward.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="m9 18 6-6-6-6"/></g></svg>"##),
    ("icons/code.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m5.5 4.5-3 3.5 3 3.5M10.5 4.5l3 3.5-3 3.5"/></svg>"##),
    ("icons/quote.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4v8M6 5h7M6 8h7M6 11h5"/></svg>"##),
    ("icons/olist.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M6.5 4H14M6.5 8H14M6.5 12H14M2.5 3h1v3M2.3 9.2c.4-.6 1.7-.5 1.7.3 0 .8-1.7 1.4-1.7 2.5H4"/></svg>"##),
    ("icons/list.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M6 4h8M6 8h8M6 12h8"/><circle cx="2.8" cy="4" r=".6"/><circle cx="2.8" cy="8" r=".6"/><circle cx="2.8" cy="12" r=".6"/></svg>"##),
    ("icons/link.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M7 9a2.5 2.5 0 0 0 3.5 0l2-2A2.5 2.5 0 0 0 9 3.5l-.7.7M9 7a2.5 2.5 0 0 0-3.5 0l-2 2A2.5 2.5 0 0 0 7 12.5l.7-.7"/></svg>"##),
    ("icons/image.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="3" width="12" height="10" rx="2"/><circle cx="6" cy="6.5" r="1.2"/><path d="m3 12 3.5-3.5L9 11l2-2 3 3"/></svg>"##),
    ("icons/sort.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M5 3v10M2.5 10.5 5 13l2.5-2.5M11 13V3M8.5 5.5 11 3l2.5 2.5"/></svg>"##),
    ("icons/term.svg", include_bytes!("../assets/icons/terminal.svg")),
    ("fennec.svg", include_bytes!("../assets/fennec.svg")),
    // The starter project's fox (FEN-474), the line glyph fennec-project.svg
    // drawn by `fen thread icon` in orange, light and dark.
    ("fennec-project.png", include_bytes!("../assets/fennec-project.png")),
    ("fennec-project-dark.png", include_bytes!("../assets/fennec-project-dark.png")),
    ("agents/antigravity.png", include_bytes!("../assets/agents/antigravity.png")),
    ("agents/claudecode.png", include_bytes!("../assets/agents/claudecode.png")),
    ("agents/codex.png", include_bytes!("../assets/agents/codex.png")),
    ("agents/cursor.png", include_bytes!("../assets/agents/cursor.png")),
    ("agents/kimi.png", include_bytes!("../assets/agents/kimi.png")),
    ("agents/zcode.png", include_bytes!("../assets/agents/zcode.png")),
    ("agents/kimi-dark.png", include_bytes!("../assets/agents/kimi-dark.png")),
    ("agents/opencode.png", include_bytes!("../assets/agents/opencode.png")),
    ("agents/pi.png", include_bytes!("../assets/agents/pi.png")),
    ("agents/xai.png", include_bytes!("../assets/agents/xai.png")),
    ("icons/search.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="m21 21-4.34-4.34"/><circle cx="11" cy="11" r="8"/></g></svg>"##),
    ("icons/sidebar.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/></g></svg>"##),
    ("icons/plus.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M5 12h14M12 5v14"/></g></svg>"##),
    // FEN-291: the Main channel's rail icon (Lucide message-circle).
    ("icons/message-circle.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M7.9 20A9 9 0 1 0 4 16.1L2 22Z"/></g></svg>"##),
    ("icons/gear.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/></g></svg>"##),
    ("icons/chat.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3 4.5A1.5 1.5 0 0 1 4.5 3h7A1.5 1.5 0 0 1 13 4.5v5a1.5 1.5 0 0 1-1.5 1.5H7l-3 2.2V11h0a1 1 0 0 1-1-1Z"/></svg>"##),
    ("icons/clock.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="5.75"/><path d="M8 5v3.2l2.1 1.3"/></svg>"##),
    ("icons/check.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m3.5 8.5 3 3 6-7"/></svg>"##),
    // FEN-366: a message's hover actions, Grok Bot's glyphs drawn in this set's
    // 16 px, 1.5 px line: reply (a U-turn arrow back to the left) and more.
    ("icons/reply.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9.5 2.5 6 6 2.5"/><path d="M2.5 6h7a4 4 0 0 1 0 8H7.5"/></svg>"##),
    ("icons/more.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="#000"><circle cx="3.5" cy="8" r="1.25"/><circle cx="8" cy="8" r="1.25"/><circle cx="12.5" cy="8" r="1.25"/></svg>"##),
    // FEN-769 (#3044): the expanded screen's minimize: one horizontal line.
    ("icons/minimize.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M6 12h12"/></g></svg>"##),
    ("icons/close.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M18 6 6 18M6 6l12 12"/></g></svg>"##),
    // FEN-749: Stop session (Lucide "square", the chrome icons' wrapper).
    ("icons/stop.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><rect x="5" y="5" width="14" height="14" rx="2"/></g></svg>"##),
    // FEN-318: the channel box's send button.
    ("icons/arrow-up.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5 8 3l4.5 4.5"/></svg>"##),
    ("icons/arrow-down.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 3v10M3.5 8.5 8 13l4.5-4.5"/></svg>"##),
    ("icons/chevron.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m4.5 6.5 3.5 3.5 3.5-3.5"/></svg>"##),
    ("icons/chevron-centered.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m4.5 6.25 3.5 3.5 3.5-3.5"/></svg>"##),
    ("icons/file.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/></g></svg>"##),
    ("icons/file-text.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><g transform="scale(.6667)" stroke-width="2.25"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/></g></svg>"##),
    // FEN-537: flat vector file-format thumbnail layers (32×38 grid, no shadows).
    ("icons/file-thumb-base.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38"><rect x="0.5" y="0.5" width="31" height="37" rx="5.5" fill="#000"/></svg>"##),
    ("icons/file-thumb-band.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38"><path fill="#000" d="M0.5 27H31.5V32A5.5 5.5 0 0 1 26 37.5H6A5.5 5.5 0 0 1 0.5 32Z"/></svg>"##),
    ("icons/file-thumb-border.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38"><rect x="0.5" y="0.5" width="31" height="37" rx="5.5" fill="none" stroke="#000" stroke-width="1"/></svg>"##),
    ("icons/file-thumb-doc.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><rect x="5" y="6.5" width="22" height="3.2" rx="1.6"/><rect x="5" y="12.5" width="22" height="3.2" rx="1.6"/><rect x="5" y="18.5" width="13" height="3.2" rx="1.6"/></svg>"##),
    ("icons/file-thumb-pdf.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5.5h8.5L23 11v11.5a1.5 1.5 0 0 1-1.5 1.5h-12A1.5 1.5 0 0 1 8 22.5v-15.5A1.5 1.5 0 0 1 9 5.5Z"/><path d="M17.5 5.5V11H23"/><path d="M11.5 15.5h9M11.5 19.5h6"/></svg>"##),
    ("icons/file-thumb-sheet.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><rect x="5" y="6.5" width="9.5" height="3.8" rx="1.2"/><rect x="17.5" y="6.5" width="9.5" height="3.8" rx="1.2"/><rect x="5" y="12.5" width="9.5" height="3.8" rx="1.2"/><rect x="17.5" y="12.5" width="9.5" height="3.8" rx="1.2"/><rect x="5" y="18.5" width="9.5" height="3.8" rx="1.2"/><rect x="17.5" y="18.5" width="9.5" height="3.8" rx="1.2"/></svg>"##),
    ("icons/file-thumb-slide.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="6.5" width="21" height="14.5" rx="2"/><path d="M11 17v-3.5M16 17v-6M21 17v-4.5"/></svg>"##),
    ("icons/file-thumb-archive.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><rect x="13" y="5.5" width="3" height="2.4" rx="0.8"/><rect x="16" y="8.5" width="3" height="2.4" rx="0.8"/><rect x="13" y="11.5" width="3" height="2.4" rx="0.8"/><rect x="16" y="14.5" width="3" height="2.4" rx="0.8"/><rect x="12.5" y="18" width="7" height="5" rx="1.6"/></svg>"##),
    ("icons/file-thumb-audio.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><rect x="6" y="12" width="2.6" height="5" rx="1.3"/><rect x="10.4" y="8.5" width="2.6" height="12" rx="1.3"/><rect x="14.7" y="6" width="2.6" height="17" rx="1.3"/><rect x="19" y="9.5" width="2.6" height="10" rx="1.3"/><rect x="23.4" y="11.5" width="2.6" height="6" rx="1.3"/></svg>"##),
    ("icons/file-thumb-video.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><path d="M11.5 8.8c0-1.3 1.4-2.1 2.5-1.4l9.2 5.7c1.1.7 1.1 2.2 0 2.9L14 21.7c-1.1.7-2.5-.1-2.5-1.4V8.8Z"/></svg>"##),
    ("icons/file-thumb-code.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M11 10.5 6.5 14.5 11 18.5M21 10.5l4.5 4-4.5 4M17.5 8.5l-3 12"/></svg>"##),
    ("icons/file-thumb-other.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 38" fill="#000"><rect x="6" y="9.5" width="20" height="3" rx="1.5"/><rect x="6" y="15.5" width="14" height="3" rx="1.5"/></svg>"##),
    // FEN-445: watcher icons, on a 24 grid with the stroke the owner
    // agent's drawings get (1.85 = 1.23 px at 16 px, Grok Bot's Routines
    // icons) and their proportions: a round icon is a circle r 10.5, a
    // square one 19 wide (a square looks bigger than a circle of the same
    // width), so both built-ins weigh the same. Board patrol is a board
    // with two columns; watcher review a cycle around a check; the
    // default, for a watcher with no (or a refused) drawing, an eye.
    ("icons/watcher-board-patrol.svg", include_bytes!("../assets/icons/watcher-board-patrol.svg")),
    ("icons/watcher-review.svg", include_bytes!("../assets/icons/watcher-review.svg")),
    ("icons/routine-progress.svg", include_bytes!("../assets/icons/routine-progress.svg")),
    ("icons/routine-recovery.svg", include_bytes!("../assets/icons/routine-recovery.svg")),
    ("icons/routine-upkeep.svg", include_bytes!("../assets/icons/routine-upkeep.svg")),
    ("icons/watcher-default.svg", include_bytes!("../assets/icons/watcher-default.svg")),
    // FEN-444: Sessions cards' status slot (Linear-style marks, 16-unit box,
    // drawn at 12 px like the activity spinner). One mark per state, no
    // ornament: In review a ring with a check, Needs you a ring with a dot,
    // Failed a ring with a cross, Done a disc with the check cut out,
    // Unknown a dashed ring, Stalled the spinner's arc standing still.
    ("icons/status-review.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6.6"/><path d="m5.3 8.2 1.8 1.8 3.6-3.7"/></svg>"##),
    ("icons/status-you.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6.6" fill="none" stroke="#000" stroke-width="1.7"/><circle cx="8" cy="8" r="2.9" fill="#000"/></svg>"##),
    ("icons/status-failed.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.7" stroke-linecap="round"><circle cx="8" cy="8" r="6.6"/><path d="m5.9 5.9 4.2 4.2m0-4.2-4.2 4.2"/></svg>"##),
    ("icons/status-done.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><defs><mask id="m"><rect width="16" height="16" fill="#fff"/><path d="m5.2 8.2 1.9 1.9 3.7-3.8" fill="none" stroke="#000" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></mask></defs><circle cx="8" cy="8" r="7.4" fill="#000" mask="url(#m)"/></svg>"##),
    ("icons/status-unknown.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="#000" stroke-width="1.7" stroke-dasharray="2.6 2.6"><circle cx="8" cy="8" r="6.6"/></svg>"##),
    ("icons/status-stalled.svg", br##"<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="3.2" stroke-linecap="round"><circle cx="12" cy="12" r="9.4" stroke-opacity="0.24"/><path d="M12 2.6a9.4 9.4 0 0 1 9.4 9.4"/><path d="M9.6 9v6M14.4 9v6" stroke-width="2.6"/></svg>"##),
];

impl AssetSource for Assets {
    fn load(&self, path: &str) -> anyhow::Result<Option<Cow<'static, [u8]>>> {
        if let Some(key) = path.strip_prefix(DRAWN_PREFIX) {
            return Ok(drawn().lock().ok().and_then(|m| m.get(key).map(|b| Cow::Owned(b.to_vec()))));
        }
        Ok(FILES
            .iter()
            .find(|(p, _)| *p == path)
            .map(|(_, b)| Cow::Borrowed(*b)))
    }
    fn list(&self, path: &str) -> anyhow::Result<Vec<SharedString>> {
        Ok(FILES
            .iter()
            .filter(|(p, _)| p.starts_with(path))
            .map(|(p, _)| SharedString::from(*p))
            .collect())
    }
}

/// FEN-445: icons the owner agent drew for watchers, registered as assets
/// under `drawn/<hash>.svg` the first time one is shown (the svg renderer
/// caches by path, so a drawing is parsed once).
const DRAWN_PREFIX: &str = "drawn/";

fn drawn() -> &'static std::sync::Mutex<std::collections::HashMap<String, std::sync::Arc<[u8]>>> {
    static DRAWN: std::sync::OnceLock<std::sync::Mutex<std::collections::HashMap<String, std::sync::Arc<[u8]>>>> =
        std::sync::OnceLock::new();
    DRAWN.get_or_init(Default::default)
}

/// A 1.5 px line icon, tinted.
pub fn icon(name: &str, size: f32, color: Hsla) -> Svg {
    svg()
        .path(SharedString::from(format!("icons/{name}.svg")))
        .size(px(size))
        .flex_none()
        .text_color(color)
}

/// A flat vector SVG layer sized to `width × height` (used for file-format thumbnails).
pub fn icon_rect(name: &str, width: f32, height: f32, color: Hsla) -> Svg {
    svg()
        .path(SharedString::from(format!("icons/{name}.svg")))
        .w(px(width))
        .h(px(height))
        .flex_none()
        .text_color(color)
}

/// FEN-749 (#3035), FEN-875: how much of its square an icon's artwork fills
/// (longest side including stroke), measured from the files, so rows can draw
/// every artwork at one size without overflowing its box: Lucide outline
/// glyphs (the terminal, `less`, `ssh`…) span ~18 of their 24 grid with
/// stroke (0.75); brand icons fill theirs.
pub const LUCIDE_FILL: f32 = 0.75;
const LUCIDE_PROGRAMS: &[&str] = &["shell", "agent", "program", "less", "rg", "ssh", "lazygit", "htop", "make", "nano"];

pub fn program_icon_fill(path: &str) -> f32 {
    let stem = std::path::Path::new(path).file_stem().and_then(|s| s.to_str()).unwrap_or_default();
    if LUCIDE_PROGRAMS.contains(&stem) { LUCIDE_FILL } else { 1.0 }
}

/// The agent icon's artwork fill (assets/agents, measured on their alpha);
/// no agent icon means the terminal glyph.
pub fn agent_icon_fill(agent: &str) -> f32 {
    match crate::sessions::agent_icon(agent) {
        Some("codex") => 0.75,
        Some("kimi") => 0.88,
        Some("pi" | "xai") => 0.92,
        Some(_) => 1.0,
        None => LUCIDE_FILL,
    }
}

/// The agent's icon (the iPhone app's), with Kimi's dark variant on dark.
pub fn agent_icon(agent: &str, size: f32) -> AnyElement {
    match crate::sessions::agent_icon(agent) {
        Some(name) => {
            if ["pi", "opencode", "cursor", "xai"].contains(&name) {
                return svg()
                    .path(SharedString::from(format!("agents/{name}.svg")))
                    .size(px(size))
                    .flex_none()
                    .text_color(c("f_text"))
                    .into_any_element();
            }
            let name = if name == "kimi" && crate::settings::get().dark {
                "kimi-dark"
            } else {
                name
            };
            img(SharedString::from(format!("agents/{name}.png")))
                .size(px(size))
                .flex_none()
                .into_any_element()
        }
        None => return icon("term", size, c("f_muted")).into_any_element(),
    }
}

/// A project's mark when it has no artwork (FEN-247): a flat circle in the
/// project's color with its uppercase initial in bold white, the same shape
/// and style as drawn project icons (FEN-380: flat, round like Grok Bot's
/// avatars; no gradient, edge or shadow).
/// A project without an icon yet: its initial on a pale tint of its colour,
/// A project's initial in a vibrant solid circle, matching the high-contrast
/// drawn icons (FEN-598 scheme A: saturated solid circle + bold white letter,
/// readable on both dark and light sidebars).
pub fn project_mark(name: &str, color: &str, size: f32) -> Div {
    let hue = crate::settings::parse_hex(color).unwrap_or(c("orange"));
    let (bg, ink) = mark_colors(hue);
    let initial: String = name
        .chars()
        .find(|ch| ch.is_alphanumeric())
        .map(|ch| ch.to_uppercase().collect())
        .unwrap_or_default();
    div()
        .size(px(size))
        .flex_none()
        .rounded_full()
        .bg(bg)
        .text_color(ink)
        .text_size(px((size * 0.46).round()))
        .font_weight(FontWeight::BOLD)
        .flex()
        .items_center()
        .justify_center()
        .child(initial)
}

/// The vibrant solid circle and pure white letter colour of `project_mark`,
/// harmonised with `projectIconColors` in internal/board/project_icon.go (FEN-598).
fn mark_colors(hue: Hsla) -> (Hsla, Hsla) {
    let s = if hue.s < 0.08 { 0.16 } else { hue.s.clamp(0.68, 0.88) };
    // Keep lightness in a vivid mid-range so white text and both dark (#0e0e0e)
    // and light (#f2f2f5) sidebars stay clearly separated.
    let l = if hue.h > 0.10 && hue.h < 0.22 { 0.44 } else { 0.48 };
    (hsla(hue.h, s, l, 1.0), hsla(0.0, 0.0, 1.0, 1.0))
}

/// The starter project's fox for the current appearance (FEN-474).
pub fn fennec_project_asset() -> &'static str {
    if crate::settings::get().dark {
        "fennec-project-dark.png"
    } else {
        "fennec-project.png"
    }
}

/// The orange-yellow activity spinner (`programs/activity-spinner.svg`, 12 px,
/// theme `working`, one turn per 900 ms) from 73fdb66 / THI-111, shared by
/// the sessions list and Running Sessions cards (FEN-352). With Reduce motion
/// on it holds still.
/// The activity spinner's side.
pub const SPINNER_SIZE: f32 = 12.0;

pub fn activity_spinner(id: impl Into<ElementId>) -> AnyElement {
    let icon = svg()
        .path("programs/activity-spinner.svg")
        .size(px(SPINNER_SIZE))
        .flex_none()
        .text_color(c("working"));
    if reduce_motion() {
        return icon.into_any_element();
    }
    icon.with_animation(
        id,
        Animation::new(std::time::Duration::from_millis(900)).repeat(),
        // One shared phase: every running spinner turns in step,
        // however late its row appeared (THI-111).
        |icon, _| icon.with_transformation(Transformation::rotate(percentage(spinner_phase()))),
    )
    .into_any_element()
}

/// FEN-1175: one shimmer cycle: the glint crosses the text in the first
/// `SHIMMER_SWEEP` of it, then the text rests.
const SHIMMER_MS: u64 = 2400;
const SHIMMER_SWEEP: f32 = 0.7;
/// Characters on each side of the glint's centre that it lights.
const SHIMMER_HALF: f32 = 6.0;
/// How far toward `glint` the brightest character goes: soft, not a flash.
const SHIMMER_PEAK: f32 = 0.75;

/// FEN-1175: a status line ("Claude Code is working") whose own text carries
/// a soft highlight sweeping left to right, from `base` toward `glint`.
/// Still text under Reduce Motion.
pub fn shimmer_text(id: impl Into<ElementId>, text: SharedString, base: Hsla, glint: Hsla) -> AnyElement {
    if reduce_motion() {
        return div().text_color(base).child(text).into_any_element();
    }
    div()
        .text_color(base)
        .with_animation(
            id,
            Animation::new(std::time::Duration::from_millis(SHIMMER_MS)).repeat(),
            move |d, t| d.child(StyledText::new(text.clone()).with_highlights(shimmer_runs(&text, t, base, glint))),
        )
        .into_any_element()
}

/// Each character's color at cycle progress `t` (0..1): a cosine bump
/// `SHIMMER_HALF` characters wide on each side, gone between sweeps.
pub(crate) fn shimmer_runs(text: &str, t: f32, base: Hsla, glint: Hsla) -> Vec<(std::ops::Range<usize>, HighlightStyle)> {
    let n = text.chars().count() as f32;
    let center = -SHIMMER_HALF + (n + 2.0 * SHIMMER_HALF) * (t / SHIMMER_SWEEP);
    let mix = |a: f32, b: f32, k: f32| a + (b - a) * k;
    text.char_indices()
        .enumerate()
        .map(|(k, (i, ch))| {
            let d = ((k as f32 - center).abs() / SHIMMER_HALF).min(1.0);
            let w = SHIMMER_PEAK * 0.5 * (1.0 + (std::f32::consts::PI * d).cos());
            let color = Hsla {
                h: if base.s < 0.01 { glint.h } else { base.h },
                s: mix(base.s, glint.s, w),
                l: mix(base.l, glint.l, w),
                a: mix(base.a, glint.a, w),
            };
            (i..i + ch.len_utf8(), HighlightStyle { color: Some(color), ..Default::default() })
        })
        .collect()
}

/// Where every activity spinner is in its 900 ms turn, from one shared clock.
pub(crate) fn spinner_phase() -> f32 {
    static START: std::sync::OnceLock<std::time::Instant> = std::sync::OnceLock::new();
    let elapsed = START.get_or_init(std::time::Instant::now).elapsed().as_millis();
    (elapsed % 900) as f32 / 900.0
}

/// FEN-444 / FEN-938: what a Sessions card's status slot shows. A running
/// thread whose agent stopped without reporting back sits in Needs you with
/// `failure_code == "stalled"`; it gets its own still mark, not Needs you's dot.
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum CardState {
    Running,
    Stalled,
    NeedsYou,
    Review,
    Failed,
    Done,
    Unknown,
}

impl CardState {
    pub fn of(status: &str, failure_code: &str) -> Self {
        match status {
            "review" => Self::Review,
            "failed" => Self::Failed,
            "resolved" => Self::Done,
            "unknown" | "input_unknown" => Self::Unknown,
            "stalled" => Self::Stalled,
            "needs_you" | "you" if failure_code == "stalled" => Self::Stalled,
            "needs_you" | "you" => Self::NeedsYou,
            _ => Self::Running,
        }
    }

    /// A stable name, for `Swap` to see the slot change.
    pub fn key(self) -> &'static str {
        match self {
            Self::Running => "running",
            Self::Stalled => "stalled",
            Self::NeedsYou => "you",
            Self::Review => "review",
            Self::Failed => "failed",
            Self::Done => "done",
            Self::Unknown => "unknown",
        }
    }

    pub fn from_key(key: &str) -> Self {
        match key {
            "stalled" => Self::Stalled,
            "you" => Self::NeedsYou,
            "review" => Self::Review,
            "failed" => Self::Failed,
            "done" => Self::Done,
            "unknown" => Self::Unknown,
            _ => Self::Running,
        }
    }
}

/// FEN-444: the still mark for a card state (Running is the spinner, drawn
/// by the caller; here it is the spinner's glyph standing still, for a copy
/// fading in or out). Same 12 px as the spinner.
pub fn card_state_mark(state: CardState) -> Svg {
    let (name, color) = match state {
        CardState::Running => return svg()
            .path("programs/activity-spinner.svg")
            .size(px(SPINNER_SIZE))
            .flex_none()
            .text_color(c("working")),
        CardState::Stalled => ("status-stalled", c("orange")),
        CardState::NeedsYou => ("status-you", c("orange")),
        CardState::Review => ("status-review", c("ok")),
        CardState::Failed => ("status-failed", c("bug")),
        CardState::Done => ("status-done", c("f_muted")),
        CardState::Unknown => ("status-unknown", c("f_muted")),
    };
    icon(name, SPINNER_SIZE, color)
}

/// Request status pill: Needs you (tint), Running, Failed (red), Resolved.
/// There is no Queued (FEN-332): a request runs from the moment it is filed,
/// so anything else (an older board's "queued") shows as Running.
pub fn status_pill(status: &str) -> Div {
    let (label, fg, bg, border) = match status {
        "failed" => (
            crate::i18n::t("failed"),
            c("bug"),
            gpui::transparent_black(),
            c("bug").opacity(0.6),
        ),
        "unknown" | "input_unknown" => (
            crate::i18n::t("unknown"),
            c("f_muted"),
            gpui::transparent_black(),
            c("f_field"),
        ),
        "needs_you" | "you" | "stalled" => (
            crate::i18n::t("needs_you"),
            c("accent_text"),
            c("tint"),
            c("orange").opacity(0.35),
        ),
        "review" => (
            crate::i18n::t("review"),
            c("accent_text"),
            c("tint"),
            c("orange").opacity(0.35),
        ),
        "resolved" => (
            crate::i18n::t("resolved"),
            c("f_muted"),
            c("f_line"),
            gpui::transparent_black(),
        ),
        _ => (
            crate::i18n::t("working"),
            c("ok"),
            gpui::transparent_black(),
            c("ok").opacity(0.45),
        ),
    };
    div()
        .flex_none()
        .px(px(7.0))
        .h(px(19.0))
        .rounded(px(5.0))
        .flex()
        .items_center()
        .text_size(px(11.0))
        .font_weight(FontWeight::MEDIUM)
        .text_color(fg)
        .bg(bg)
        .border_1()
        .border_color(border)
        .child(label)
}

/// A project's icon, always a circle (FEN-380, like Grok Bot's avatars):
/// the starter's fox, the uploaded or agent-drawn PNG, or `project_mark`.
pub fn project_icon(project: &crate::board::Project, size: f32) -> AnyElement {
    use base64::Engine;
    let round = |image: Img| {
        div()
            .size(px(size))
            .flex_none()
            .rounded_full()
            .overflow_hidden()
            .child(image.size(px(size)).rounded_full().object_fit(ObjectFit::Cover))
            .into_any_element()
    };
    if project.default_icon().is_some() {
        return round(img(fennec_project_asset()));
    }
    // FEN-474: an agent-drawn icon has a dark version.
    let icon = if crate::settings::get().dark && !project.icon_dark.is_empty() {
        &project.icon_dark
    } else {
        &project.icon
    };
    if let Some(encoded) = icon.strip_prefix("data:image/png;base64,") {
        if let Ok(bytes) = base64::engine::general_purpose::STANDARD.decode(encoded) {
            return round(img(std::sync::Arc::new(Image::from_bytes(ImageFormat::Png, bytes))));
        }
    }
    project_mark(&project.display_name(), &project.color, size).into_any_element()
}

/// Reference .side-row.sel: an outside hairline and a subtle lower shadow.
/// Shadows do not take layout space, so selection cannot move row contents.
pub fn selection_shadow() -> Vec<BoxShadow> {
    vec![
        BoxShadow {
            color: hsla(0.0, 0.0, 0.0, 0.07),
            offset: point(px(0.0), px(1.0)),
            blur_radius: px(2.0),
            spread_radius: px(0.0),
            inset: false,
        },
        BoxShadow {
            color: c("f_line"),
            offset: point(px(0.0), px(0.0)),
            blur_radius: px(0.0),
            spread_radius: px(1.0),
            inset: false,
        },
    ]
}
pub fn selection_ring() -> Vec<BoxShadow> {
    vec![BoxShadow {
        color: c("f_line"),
        offset: point(px(0.0), px(0.0)),
        blur_radius: px(0.0),
        spread_radius: px(1.0),
        inset: false,
    }]
}

/// FEN-426: a chat bubble's corner radius, Grok Bot's
/// `--sand-transcript-prose-bubble-radius` (18 px), for both sides. A
/// one-line bubble (36 px tall) is a pill.
pub const BUBBLE_RADIUS: f32 = 18.0;

/// FEN-426: Grok Bot's transcript bubble surface (`sand-message`). The fill
/// is `fill`, with a sheen that fades from white at the top to nothing at
/// the bottom, and a 0.5 px edge inside it: a ring of the text color plus a
/// white line along the top and the bottom. The edge is what makes Grok's
/// corners look crisp: without it the arc is only a low-contrast fill
/// against the page, and its antialiasing reads as blur. The corners stay
/// circular arcs, as in Grok (plain CSS `border-radius`).
///
/// The edge is two absolutely placed overlays with 0.5 px borders, so it
/// takes no layout space and costs no extra frames. Not inset box shadows:
/// gpui snaps a shadow's hole outward to whole device pixels, so a 0.5 px
/// inset edge vanishes on a 1x display; a quad border is antialiased, one
/// device pixel on Retina and a half-strength line at 1x.
///
/// Grok Bot 1.4.0's theme tables (alpha of the text color, or of white):
/// ring `border/quaternary-translucent` 4% dark / 6% light, the lines
/// `specular/secondary` 3% / 16%, the sheen `specular/secondary` (agent) or
/// `specular/quaternary` 1% / 6% (person).
pub fn bubble_surface<E: Styled + ParentElement>(el: E, fill: Hsla, agent: bool) -> E {
    let dark = crate::settings::get().dark;
    let white = hsla(0.0, 0.0, 1.0, 1.0);
    let line = white.opacity(if dark { 0.03 } else { 0.16 });
    let sheen = match (agent, dark) {
        (true, true) => 0.03,
        (true, false) => 0.16,
        (false, true) => 0.01,
        (false, false) => 0.06,
    };
    let ring = c("f_text").opacity(if dark { 0.04 } else { 0.06 });
    let edge = || div().absolute().top_0().left_0().right_0().bottom_0().rounded(px(BUBBLE_RADIUS));
    el.relative()
        .rounded(px(BUBBLE_RADIUS))
        .bg(linear_gradient(
            180.0,
            linear_color_stop(over(fill, white.opacity(sheen)), 0.0),
            linear_color_stop(fill, 1.0),
        ))
        .child(edge().border(px(HAIRLINE)).border_color(ring))
        .child(edge().border_t(px(HAIRLINE)).border_b(px(HAIRLINE)).border_color(line))
}

/// `above` composited over `below`, both possibly translucent (CSS "over").
/// `Hsla::blend` keeps `below`'s alpha, which is wrong for a translucent fill.
pub fn over(below: Hsla, above: Hsla) -> Hsla {
    let (b, a) = (Rgba::from(below), Rgba::from(above));
    let alpha = a.a + b.a * (1.0 - a.a);
    if alpha <= 0.0 {
        return below;
    }
    let mix = |x: f32, y: f32| (y * a.a + x * b.a * (1.0 - a.a)) / alpha;
    Hsla::from(Rgba { r: mix(b.r, a.r), g: mix(b.g, a.g), b: mix(b.b, a.b), a: alpha })
}

/// FEN-370: every clickable answers a press, instantly (Grok scales buttons to
/// .98 for 50 ms; GPUI can't scale a div, so the background steps instead).
/// The ladder, in both themes: rest → hover `f_line` → press `f_text` 12%.
pub const PRESS_OPACITY: f32 = 0.85;

pub fn press_bg() -> Hsla {
    c("f_text").opacity(0.12)
}

/// FEN-402: the fill of a secondary button (an `f_card` rounded rectangle
/// with an `f_field` edge: `secondary_button`, Mark done), `hover` 0 at rest to 1
/// hovered. Only the fill changes; the edge stays put. The steps are Grok
/// Bot 1.4.0's secondary button (`--cursor-bg-secondary` 8% → `-hover` 14%
/// → `-active` 20% of its text color, and light `--sand-bg-hover` 6% of
/// `#1c1c1c`): hover lays 6% of the text color over the rest fill.
pub fn secondary_fill(hover: f32) -> Hsla {
    c("f_card").blend(c("f_text").opacity(0.06 * hover))
}

/// FEN-402: a secondary button pressed, one Grok step past hover (12% of the
/// text color over the rest fill).
pub fn secondary_press() -> Hsla {
    c("f_card").blend(c("f_text").opacity(0.12))
}

/// FEN-677: where a keyboard stop sits in the window's Tab order. Text
/// fields keep gpui's default 0, so from the message box Tab goes to the
/// channel's buttons, the project pane (its tabs, then the Sessions cards),
/// the sidebar's projects, its top row (search, New project), then
/// Settings, and around again. A dialog's stops are cycled on their own
/// (`keyboard::trap`).
pub mod tab_tier {
    pub const CHANNEL: isize = 1;
    pub const PANE: isize = 2;
    pub const RAIL: isize = 3;
    pub const RAIL_TOP: isize = 4;
    pub const RAIL_FOOT: isize = 5;
    pub const OVERLAY: isize = 6;
}

/// FEN-677: the keyboard focus ring: a quiet 1 px edge in the text color,
/// following the element's own rounding, no shadow. Drawn only while the
/// keyboard moves focus (`focus_visible`),
/// never after a click.
pub fn focus_ring() -> Hsla {
    c("f_text").opacity(0.55)
}

/// FEN-677: makes a clickable a Tab stop at `tier`: Enter or Space clicks
/// it, and it shows `focus_ring` on its edge while focused from the
/// keyboard. Elements without an edge of their own get a clear 1 px one
/// (`edge`), so the ring doesn't move what's inside. A click still leaves
/// the focus where it was (the message box keeps the cursor).
pub fn key_stop(element: Stateful<Div>, tier: isize, edge: bool) -> Stateful<Div> {
    let element = if edge { element.border_1().border_color(transparent_black()) } else { element };
    element
        .tab_index(tier)
        .focus_visible(|s| s.border_color(focus_ring()))
        .on_mouse_down(MouseButton::Left, |_, window, _| window.prevent_default())
}

/// The menu bar's .ios-app-close/#settings metrics, reused for chrome actions.
pub fn icon_button(id: impl Into<ElementId>, name: &str) -> Stateful<Div> {
    icon_button_sized(id, name, 17.0)
}

pub fn compact_icon_button(id: impl Into<ElementId>, name: &str) -> Stateful<Div> {
    icon_button_sized(id, name, 14.0)
}

pub const CONTROL_RADIUS: f32 = 8.0;

pub fn control_radius(size: f32) -> f32 {
    CONTROL_RADIUS.min(size / 4.0)
}

/// The one shell every icon-only button uses: a fixed `size`-square rounded
/// rectangle that hovers `f_line` and presses `press_bg()`. Compact controls
/// use a quarter of their side length, capped at the shared 8 pt radius.
pub fn round_button(id: impl Into<ElementId>, size: f32) -> Stateful<Div> {
    round_shape(id, size).hover(|s| s.bg(c("f_line"))).active(|s| s.bg(press_bg()))
}

/// `round_button` without its hover and press, for the few icon buttons
/// that keep their own fills (the message tray's Grok steps). GPUI allows
/// one `.hover()` per element.
pub fn round_shape(id: impl Into<ElementId>, size: f32) -> Stateful<Div> {
    div()
        .id(id)
        .size(px(size))
        .flex_none()
        .rounded(px(control_radius(size)))
        .flex()
        .items_center()
        .justify_center()
}

/// Circular controls keep a fixed square hit area and a fully round hover/press.
/// Send and composer quote dismissal intentionally use this exception (FEN-797).
pub fn circular_shape(id: impl Into<ElementId>, size: f32) -> Stateful<Div> {
    round_shape(id, size).rounded_full()
}

pub fn send_shape(id: impl Into<ElementId>, size: f32) -> Stateful<Div> {
    circular_shape(id, size)
}

fn icon_button_sized(id: impl Into<ElementId>, name: &str, glyph_size: f32) -> Stateful<Div> {
    round_button(id, 28.0)
        .group("chrome-action")
        .text_color(c("f_muted"))
        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
        .child(
            svg()
                .path(SharedString::from(format!("icons/{name}.svg")))
                .text_color(c("f_muted"))
                .group_hover("chrome-action", |s| s.text_color(c("f_text")))
                .size(px(glyph_size)),
        )
}

/// FEN-318: macOS's Accessibility › Display › Reduce motion (or
/// FENNEC_REDUCE_MOTION=1/0, for screenshots and tests); looping animations
/// hold still when it is on. Under `#[cfg(test)]`, ignore the host macOS
/// Accessibility setting so motion tests do not depend on the runner or
/// developer machine's system preferences (GitHub Actions `macos-15` enables
/// Reduce Motion by default).
pub fn reduce_motion() -> bool {
    if let Some(v) = std::env::var_os("FENNEC_REDUCE_MOTION") {
        if v == "1" {
            return true;
        }
        if v == "0" {
            return false;
        }
    }
    #[cfg(all(target_os = "macos", not(test)))]
    unsafe {
        use objc2::msg_send;
        use objc2::runtime::AnyObject;
        let workspace: *mut AnyObject = msg_send![objc2::class!(NSWorkspace), sharedWorkspace];
        if workspace.is_null() {
            return false;
        }
        let reduce: bool = msg_send![workspace, accessibilityDisplayShouldReduceMotion];
        reduce
    }
    #[cfg(any(not(target_os = "macos"), test))]
    false
}

pub fn drag_titlebar(event: &MouseDownEvent, window: &mut Window, _: &mut App) {
    if event.click_count == 2 {
        window.zoom_window();
    } else {
        window.start_window_move();
    }
}

#[cfg(test)]
mod control_shape_tests {
    use super::control_radius;

    #[test]
    fn control_corners_are_soft_without_becoming_circles() {
        assert_eq!(control_radius(20.0), 5.0);
        assert_eq!(control_radius(28.0), 7.0);
        assert_eq!(control_radius(36.0), 8.0);
        assert_eq!(control_radius(50.0), 8.0);
        for size in [15.0, 20.0, 28.0, 36.0, 50.0] {
            assert!(control_radius(size) < size / 2.0);
        }
    }
}

#[cfg(test)]
mod over_tests {
    use super::over;
    use gpui::{hsla, Rgba};

    #[test]
    fn over_composites_translucent_colors_like_css() {
        // FEN-426: Grok's dark sheen (white 3%) over the agent fill (text 4.7%).
        let fill = hsla(0.0, 0.0, 0.98, 0.047);
        let top = Rgba::from(over(fill, hsla(0.0, 0.0, 1.0, 0.03)));
        assert!((top.a - (0.03 + 0.047 * 0.97)).abs() < 1e-4);
        assert!(top.r > 0.98 && top.r <= 1.0);
        // Nothing over it leaves it as it was; an opaque top replaces it.
        let same = Rgba::from(over(fill, hsla(0.0, 0.0, 1.0, 0.0)));
        assert!((same.a - 0.047).abs() < 1e-4);
        assert!((Rgba::from(over(fill, hsla(0.0, 0.0, 0.0, 1.0))).a - 1.0).abs() < 1e-6);
    }
}

#[cfg(test)]
mod card_state_tests {
    use super::CardState;

    #[test]
    fn a_resource_wait_stays_running_and_only_a_real_failure_gets_the_cross() {
        assert_eq!(CardState::of("working", ""), CardState::Running);
        assert_eq!(CardState::of("failed", ""), CardState::Failed);
    }

    #[test]
    fn a_stalled_thread_is_told_apart_from_one_asking_and_from_running() {
        assert_eq!(CardState::of("working", ""), CardState::Running);
        assert_eq!(CardState::of("queued", ""), CardState::Running, "status_pill's fallback");
        assert_eq!(CardState::of("you", "stalled"), CardState::Stalled);
        assert_eq!(CardState::of("you", "asking"), CardState::NeedsYou);
        assert_eq!(CardState::of("you", ""), CardState::NeedsYou);
        assert_eq!(CardState::of("review", ""), CardState::Review);
        assert_eq!(CardState::of("failed", "other"), CardState::Failed);
        assert_eq!(CardState::of("resolved", "stalled"), CardState::Done);
        assert_eq!(CardState::of("input_unknown", ""), CardState::Unknown);
    }

    #[test]
    fn markdown_code_blocks_are_rounded_borderless_and_horizontally_scrollable() {
        let style = super::markdown_style();
        let code_block = style.code_block();
        assert_eq!(code_block.corner_radii.top_left, Some(gpui::px(12.0).into()));
        assert_eq!(code_block.corner_radii.top_right, Some(gpui::px(12.0).into()));
        assert_eq!(code_block.corner_radii.bottom_left, Some(gpui::px(12.0).into()));
        assert_eq!(code_block.corner_radii.bottom_right, Some(gpui::px(12.0).into()));
        assert_eq!(code_block.border_widths.top, Some(gpui::px(0.0).into()));
        assert_eq!(code_block.border_widths.right, Some(gpui::px(0.0).into()));
        assert_eq!(code_block.border_widths.bottom, Some(gpui::px(0.0).into()));
        assert_eq!(code_block.border_widths.left, Some(gpui::px(0.0).into()));
        assert_eq!(code_block.overflow.x, Some(gpui::Overflow::Scroll));
    }

    #[test]
    fn keys_round_trip() {
        use CardState::*;
        for s in [Running, Stalled, NeedsYou, Review, Failed, Done, Unknown] {
            assert_eq!(CardState::from_key(s.key()), s);
        }
    }
}

/// FEN-472 (#753): the menu bar's meter (Computers' CPU, Memory and Disk:
/// `.runtime-disk-track` in native/macos/UI/panel.css), the same in both
/// themes: a 1.4 pt track of orange at 14% (`#f38d2524`), 2 pt corners,
/// filled `fraction` (0–1) in `fill` (the menu bar's orange; a caller may
/// pass red for a low value, the track takes its tint).
pub const METER_H: f32 = 1.4;
pub const METER_TRACK_ALPHA: f32 = 0x24 as f32 / 255.0;

pub fn meter(fraction: f32, fill: Hsla) -> Div {
    div()
        .w_full()
        .h(px(METER_H))
        .rounded(px(2.0))
        .overflow_hidden()
        .bg(fill.opacity(METER_TRACK_ALPHA))
        .child(div().h_full().w(relative(fraction.clamp(0.0, 1.0))).rounded(px(2.0)).bg(fill))
}

#[cfg(test)]
mod shimmer_tests {
    use super::{shimmer_runs, SHIMMER_PEAK};
    use gpui::hsla;

    fn lit(text: &str, t: f32) -> Vec<f32> {
        let base = hsla(0.0, 0.0, 0.5, 1.0);
        let glint = hsla(0.0, 0.0, 0.9, 1.0);
        shimmer_runs(text, t, base, glint).into_iter().map(|(_, s)| s.color.unwrap().l).collect()
    }

    // FEN-1175: the glint moves left to right and rests between sweeps.
    #[test]
    fn the_glint_sweeps_left_to_right_then_rests() {
        let text = "Claude Code is working";
        let brightest = |t: f32| {
            let l = lit(text, t);
            l.iter().enumerate().max_by(|a, b| a.1.total_cmp(b.1)).unwrap().0
        };
        assert!(brightest(0.2) < brightest(0.4) && brightest(0.4) < brightest(0.6));
        assert!(lit(text, 0.9).iter().all(|l| (*l - 0.5).abs() < 1e-4), "rests after the sweep");
        assert!(lit(text, 0.35).iter().all(|l| *l <= 0.5 + 0.4 * SHIMMER_PEAK + 1e-4), "soft peak");
        // Multi-byte text keeps char boundaries.
        let runs = shimmer_runs("Claude Code \u{6b63}\u{5728}\u{5904}\u{7406}", 0.5, hsla(0.,0.,0.5,1.), hsla(0.,0.,0.9,1.));
        assert_eq!(runs.len(), "Claude Code \u{6b63}\u{5728}\u{5904}\u{7406}".chars().count());
        assert_eq!(runs.last().unwrap().0.end, "Claude Code \u{6b63}\u{5728}\u{5904}\u{7406}".len());
    }
}
