// Styles of the presentation editor. Colours are variables so the page
// follows the pad accent and, where allowed, the system's dark mode.
export const SLIDES_CSS = `
html, body { height: 100%; }
body { margin: 0; overflow: hidden; font: 14px system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
.sl-app {
  --sl-bg: #eef1f5; --sl-chrome: #ffffff; --sl-border: #d4d8dd; --sl-text: #1a2230; --sl-muted: #6b7684;
  --sl-accent: var(--primary-color, #7c4dff); --sl-accent-text: var(--primary-text-color, #ffffff);
  --sl-danger: #a4262c;
  display: flex; flex-direction: column; height: 100%; background: var(--sl-bg); color: var(--sl-text);
}
@media (prefers-color-scheme: dark) {
  .slides-dark-allowed .sl-app {
    --sl-bg: #12161c; --sl-chrome: #1d242e; --sl-border: #2f3946; --sl-text: #e6ebf1; --sl-muted: #8b97a6;
    color-scheme: dark;
  }
}
.sl-topbar {
  display: flex; align-items: center; gap: 12px; flex-wrap: wrap; padding: 8px 12px; padding-top: max(8px, env(safe-area-inset-top));
  background: var(--sl-chrome); border-bottom: 1px solid var(--sl-border);
}
.sl-title {
  font: 600 16px inherit; font-family: inherit; color: var(--sl-text); background: transparent; border: 1px solid transparent;
  border-radius: 4px; padding: 4px 6px; min-width: 180px; max-width: 320px;
}
.sl-title:hover, .sl-title:focus { border-color: var(--sl-border); outline: none; }
.sl-tools, .sl-group { display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
.sl-tools { gap: 12px; }
.sl-group + .sl-group { padding-left: 12px; border-left: 1px solid var(--sl-border); }
.sl-btn, .sl-select, .sl-add-slide, .sl-menu-item {
  font: inherit; color: var(--sl-text); background: transparent; border: 1px solid transparent; border-radius: 4px;
  padding: 4px 8px; cursor: pointer; white-space: nowrap;
}
.sl-select { border-color: var(--sl-border); background: var(--sl-chrome); padding: 3px 4px; }
.sl-btn:hover:not(:disabled), .sl-menu-item:hover { background: var(--sl-bg); border-color: var(--sl-border); }
.sl-btn:disabled, .sl-select:disabled { opacity: .45; cursor: default; }
.sl-danger:not(:disabled) { color: var(--sl-danger); }
.sl-menu { position: relative; }
.sl-menu-list {
  position: absolute; z-index: 20; top: 100%; left: 0; margin-top: 2px; min-width: 180px; padding: 4px;
  display: flex; flex-direction: column; background: var(--sl-chrome); border: 1px solid var(--sl-border); border-radius: 6px;
  box-shadow: 0 8px 24px rgba(0,0,0,.15);
}
.sl-menu-end { left: auto; right: 0; }
.sl-menu-list[hidden] { display: none; }
.sl-menu-item { text-align: left; }
.sl-color { display: inline-flex; align-items: center; gap: 4px; padding: 0 4px; cursor: pointer; }
.sl-color input { width: 28px; height: 24px; padding: 0; border: 1px solid var(--sl-border); border-radius: 4px; background: none; cursor: pointer; }
.sl-color input:disabled { opacity: .45; cursor: default; }
.sl-color-label { font-size: 12px; color: var(--sl-muted); white-space: nowrap; }
.sl-main { flex: 1; display: flex; min-height: 0; }
.sl-sidebar {
  width: 216px; flex: none; display: flex; flex-direction: column; background: var(--sl-chrome);
  border-right: 1px solid var(--sl-border);
}
.sl-thumbs { flex: 1; overflow-y: auto; padding: 12px 8px; display: flex; flex-direction: column; gap: 12px; }
.sl-add-slide { margin: 8px; border-color: var(--sl-border); }
.sl-thumb { position: relative; display: flex; gap: 6px; align-items: flex-start; outline: none; cursor: pointer; }
.sl-thumb-num { width: 16px; flex: none; text-align: right; font-size: 12px; color: var(--sl-muted); padding-top: 2px; }
.sl-thumb-frame {
  position: relative; overflow: hidden; border: 2px solid var(--sl-border); border-radius: 4px; background: #fff; flex: none;
}
.sl-thumb-frame .sl-slide { pointer-events: none; }
.sl-current .sl-thumb-frame { border-color: var(--sl-accent); }
.sl-thumb:focus-visible .sl-thumb-frame { box-shadow: 0 0 0 2px var(--sl-accent); }
.sl-hidden .sl-thumb-frame { opacity: .45; }
.sl-thumb-dots { position: absolute; left: 26px; bottom: 6px; display: flex; gap: 3px; }
.sl-dot { width: 10px; height: 10px; border-radius: 50%; border: 1px solid #fff; }
.sl-thumb-actions { position: absolute; right: 4px; top: 4px; display: none; gap: 2px; }
.sl-thumb:hover .sl-thumb-actions, .sl-thumb:focus-within .sl-thumb-actions { display: flex; }
.sl-mini { font: 12px inherit; width: 22px; height: 22px; padding: 0; border: 1px solid var(--sl-border); border-radius: 4px; background: var(--sl-chrome); color: var(--sl-text); cursor: pointer; }
.sl-drop-before .sl-thumb-frame { box-shadow: 0 -4px 0 -1px var(--sl-accent); }
.sl-drop-after .sl-thumb-frame { box-shadow: 0 4px 0 -1px var(--sl-accent); }
.sl-work { flex: 1; display: flex; flex-direction: column; min-width: 0; }
.sl-stage { flex: 1; min-height: 0; display: flex; align-items: center; justify-content: center; overflow: hidden; }
.sl-canvas { position: relative; box-shadow: 0 2px 12px rgba(0,0,0,.18); touch-action: none; }
.sl-notes {
  height: 96px; flex: none; resize: vertical; margin: 0 16px 12px; padding: 8px 10px; font: inherit; color: var(--sl-text);
  background: var(--sl-chrome); border: 1px solid var(--sl-border); border-radius: 6px;
}
.sl-status {
  display: flex; align-items: center; gap: 16px; height: 24px; padding: 0 12px; font-size: 12px; color: var(--sl-muted);
  background: var(--sl-chrome); border-top: 1px solid var(--sl-border);
}
.sl-flash { flex: 1; color: var(--sl-danger); font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sl-slide { position: absolute; left: 0; top: 0; transform-origin: 0 0; overflow: hidden; }
.sl-el { position: absolute; box-sizing: border-box; transform-origin: 50% 50%; }
.sl-el-svg { position: absolute; inset: 0; }
.sl-text { position: absolute; inset: 0; display: flex; flex-direction: column; padding: 0.2em 0.3em; box-sizing: border-box; line-height: 1.2; overflow: hidden; }
.sl-text-inner { white-space: pre-wrap; overflow-wrap: break-word; outline: none; min-height: 1.2em; }
.sl-li { padding-left: calc(var(--level, 1) * 1.3em); }
.sl-li::before { content: attr(data-mark); display: inline-block; width: 1.3em; margin-left: -1.3em; text-align: left; white-space: nowrap; }
.sl-editing { cursor: text; }
.sl-slide-main .sl-placeholder { position: relative; }
.sl-slide-main .sl-placeholder::after {
  content: attr(data-placeholder); position: absolute; inset: 0; pointer-events: none; color: var(--sl-muted); opacity: .8;
}
.sl-fmt { min-width: 28px; }
.sl-fmt-bold { font-weight: 700; } .sl-fmt-italic { font-style: italic; } .sl-fmt-underline { text-decoration: underline; } .sl-fmt-strikethrough { text-decoration: line-through; }
.sl-btn[aria-pressed="true"] { background: var(--sl-bg); border-color: var(--sl-accent); }
.sl-slide-main .sl-el-text { outline: 1px dashed transparent; }
.sl-slide-main .sl-el-text:hover { outline-color: rgba(120,130,140,.5); }
.sl-image { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; }
.sl-alt { width: 180px; font: inherit; color: var(--sl-text); background: var(--sl-chrome); border: 1px solid var(--sl-border); border-radius: 4px; padding: 3px 6px; }
.sl-alt[hidden] { display: none; }
.sl-image-missing { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; background: #e5e8ec; color: #6b7684; font-size: 24px; }
.sl-sel { position: absolute; box-sizing: border-box; border: calc(2px * var(--inv, 1)) solid var(--sl-accent); pointer-events: none; transform-origin: 50% 50%; }
.sl-handle {
  position: absolute; width: calc(10px * var(--inv, 1)); height: calc(10px * var(--inv, 1)); background: #fff;
  border: calc(1.5px * var(--inv, 1)) solid var(--sl-accent); border-radius: 2px; box-sizing: border-box; pointer-events: auto;
  transform: translate(-50%, -50%);
}
.sl-h-nw { left: 0; top: 0; cursor: nwse-resize; } .sl-h-n { left: 50%; top: 0; cursor: ns-resize; }
.sl-h-ne { left: 100%; top: 0; cursor: nesw-resize; } .sl-h-e { left: 100%; top: 50%; cursor: ew-resize; }
.sl-h-se { left: 100%; top: 100%; cursor: nwse-resize; } .sl-h-s { left: 50%; top: 100%; cursor: ns-resize; }
.sl-h-sw { left: 0; top: 100%; cursor: nesw-resize; } .sl-h-w { left: 0; top: 50%; cursor: ew-resize; }
.sl-guide { position: absolute; background: #e0218a; pointer-events: none; }
.sl-guide-x { top: 0; bottom: 0; width: calc(1px * var(--inv, 1)); }
.sl-guide-y { left: 0; right: 0; height: calc(1px * var(--inv, 1)); }
.sl-chat { width: 300px; flex: none; min-height: 0; display: flex; background: var(--sl-chrome); border-left: 1px solid var(--sl-border); }
.sl-chat[hidden] { display: none; }
.sl-chat ep-chat-panel { flex: 1; min-width: 0; height: 100%; }
.sl-unread { font-weight: 700; color: var(--sl-accent); }
.sl-name { margin: 4px 8px; padding: 6px 8px; font: inherit; color: inherit; background: var(--sl-bg); border: 1px solid var(--sl-border); border-radius: 6px; }
.sl-name-btn { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sl-menu-list .sl-color { padding: 4px 8px; }
.sl-menu-list .sl-select { margin: 4px 8px; }
.sl-history { position: fixed; inset: 0; z-index: 60; display: flex; flex-direction: column; background: var(--sl-bg); color: var(--sl-text); outline: none; }
.sl-history-head { display: flex; align-items: center; gap: 8px; padding: 8px 12px; padding-top: max(8px, env(safe-area-inset-top)); background: var(--sl-chrome); border-bottom: 1px solid var(--sl-border); }
.sl-history-title { flex: 1; }
.sl-history-restore { background: var(--sl-accent) !important; color: var(--sl-accent-text); }
.sl-history-restore[hidden] { display: none; }
.sl-history-main { flex: 1; min-height: 0; display: flex; }
.sl-history-slides { flex: 1; min-width: 0; overflow-y: auto; padding: 24px; display: flex; flex-direction: column; align-items: center; gap: 20px; }
.sl-history-slide { position: relative; flex: none; overflow: hidden; background: #fff; box-shadow: 0 2px 12px rgba(0,0,0,.18); }
.sl-history-slide.sl-hidden { opacity: .45; }
.sl-history-slide .sl-slide { pointer-events: none; }
.sl-history-list { width: 280px; flex: none; overflow-y: auto; background: var(--sl-chrome); border-left: 1px solid var(--sl-border); }
.sl-history-version { display: block; width: 100%; padding: 10px 12px; text-align: left; font: inherit; color: inherit; background: none; border: 0; border-bottom: 1px solid var(--sl-border); cursor: pointer; }
.sl-history-version:hover, .sl-history-version[aria-current="true"] { background: var(--sl-bg); }
.sl-history-version[aria-current="true"] { box-shadow: inset 3px 0 0 var(--sl-accent); }
.sl-history-when { font-weight: 600; }
.sl-history-now { margin-left: 8px; font-size: 12px; color: var(--sl-accent); }
.sl-history-who { display: block; margin-top: 2px; font-size: 12px; color: var(--sl-muted); }
.sl-history-note { margin: 0; padding: 16px; color: var(--sl-muted); }
.sl-rot { left: 50%; top: calc(-28px * var(--inv, 1)); border-radius: 50%; cursor: grab; }
.sl-remote { position: absolute; box-sizing: border-box; border: calc(2px * var(--inv, 1)) solid var(--c); pointer-events: none; transform-origin: 50% 50%; }
.sl-remote-name {
  position: absolute; left: 0; bottom: 100%; padding: 1px 6px; white-space: nowrap; color: #fff; background: var(--c);
  font: calc(12px * var(--inv, 1)) system-ui, sans-serif; border-radius: 3px 3px 3px 0;
}
.sl-readonly .sl-canvas { cursor: default; }
.sl-readonly .sl-thumb-actions { display: none !important; }
.sl-wrong { margin: 15vh auto; max-width: 480px; text-align: center; }
.sl-wrong a { color: var(--sl-accent); }
.sl-hidden .sl-thumb-num::after { content: "⊘"; display: block; }
.sl-mini[aria-pressed="true"] { border-color: var(--sl-accent); }
a.sl-btn { text-decoration: none; }
.sl-show { position: fixed; inset: 0; z-index: 1000; background: #000; outline: none; user-select: none; touch-action: none; }
.sl-show-stage { position: absolute; inset: 0; overflow: hidden; }
.sl-show-black .sl-show-stage { visibility: hidden; }
.sl-show-idle { cursor: none; }
.sl-show-end { position: absolute; inset: 0; margin: 0; display: flex; align-items: center; justify-content: center; color: #9aa4b1; font-size: 20px; }
.sl-show-bar {
  position: absolute; left: 50%; bottom: max(16px, env(safe-area-inset-bottom)); transform: translateX(-50%); display: flex; align-items: center; gap: 4px;
  padding: 4px 8px; border-radius: 8px; background: rgba(20,24,30,.85); color: #e6ebf1; transition: opacity .2s;
}
.sl-show-idle .sl-show-bar { opacity: 0; }
.sl-show-bar:focus-within { opacity: 1 !important; }
.sl-show-bar button { min-width: 36px; min-height: 36px; padding: 0 8px; font: inherit; color: inherit; background: none; border: 0; border-radius: 4px; cursor: pointer; }
.sl-show-bar button:hover { background: rgba(255,255,255,.15); }
.sl-show-count { min-width: 56px; text-align: center; font-variant-numeric: tabular-nums; }
.sl-speaker {
  display: grid; grid-template-columns: 3fr 2fr; grid-template-rows: 1fr auto; gap: 12px; padding: 12px; box-sizing: border-box; height: 100vh;
  background: #12161c; color: #e6ebf1;
}
.sl-speaker-now, .sl-speaker-next { position: relative; overflow: hidden; background: #000; border-radius: 6px; }
.sl-speaker-side { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.sl-speaker-next { flex: 0 0 35%; }
.sl-speaker-notes { flex: 1; overflow-y: auto; white-space: pre-wrap; overflow-wrap: break-word; font-size: 20px; line-height: 1.45; }
.sl-speaker-bar { grid-column: 1 / -1; display: flex; align-items: center; gap: 12px; font-size: 18px; font-variant-numeric: tabular-nums; }
.sl-speaker-bar button { min-height: 40px; padding: 0 16px; font: inherit; color: inherit; background: #1d242e; border: 1px solid #2f3946; border-radius: 6px; cursor: pointer; }
.sl-speaker-time { margin-left: auto; }
@media (max-width: 700px) {
  /* The tools are one row to swipe, the slides a strip below the canvas. */
  .sl-topbar { gap: 4px; padding-bottom: 4px; }
  .sl-title { width: 100%; max-width: none; font-size: 16px; }
  .sl-tools { flex-wrap: nowrap; overflow-x: auto; width: 100%; scrollbar-width: none; }
  .sl-group { flex-wrap: nowrap; flex: none; }
  .sl-btn, .sl-select { min-height: 36px; }
  .sl-menu-list { position: fixed; top: auto; left: 12px; right: 12px; max-height: 50vh; overflow-y: auto; }
  .sl-menu-item { min-height: 40px; }
  .sl-main { flex-direction: column-reverse; }
  .sl-work { min-height: 0; }
  .sl-sidebar { width: auto; flex-direction: row; align-items: center; border-right: 0; border-top: 1px solid var(--sl-border); }
  .sl-thumbs { flex-direction: row; overflow: auto hidden; padding: 8px; }
  .sl-add-slide { flex: none; }
  .sl-thumb { flex: none; }
  .sl-thumb-num { display: none; }
  .sl-thumb-dots { left: 6px; }
  .sl-history-main { flex-direction: column; }
  .sl-history-slides { padding: 12px; }
  .sl-history-list { width: auto; height: 35%; border-left: 0; border-top: 1px solid var(--sl-border); }
  .sl-chat { position: fixed; inset: 0; z-index: 30; width: auto; border: 0; padding-top: env(safe-area-inset-top); padding-bottom: env(safe-area-inset-bottom); }
  .sl-notes { height: 56px; margin: 0 8px 8px; font-size: 16px; }
}
`;
