//! The StrataOS desktop app: a native window (React, in ../src), its tray
//! icon, and the sync engine run as a sidecar (agent.rs). The window talks
//! to the engine and, through it, to the NAS; this shell only does what a
//! webview cannot: the tray, windows, start at login, file manager menus,
//! single instance and pairing links.

mod agent;
mod integration;
mod logic;
mod syncroot;

use std::path::PathBuf;
use std::sync::{Arc, Mutex};

use serde::Deserialize;
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Emitter, Manager, RunEvent, WebviewUrl, WebviewWindowBuilder, WindowEvent};
use tauri_plugin_deep_link::DeepLinkExt;

use agent::{AgentInfo, AgentState};
use logic::Action;

/// Actions received before the window was ready to take them.
#[derive(Default)]
struct Pending(Mutex<Vec<Action>>);

struct Tray {
    icon: TrayIcon,
    /// The last texts, to rebuild the menu only when they change.
    last: Option<TrayTexts>,
}

struct TrayHolder(Mutex<Option<Tray>>);

/// The path picked in the last save dialog (opened by `pick_save`): the
/// only path `save_text`/`save_bytes` may write to, once. A path coming from
/// the frontend is otherwise arbitrary (a compromised renderer could write
/// anywhere).
static PENDING_SAVE: Mutex<Option<PathBuf>> = Mutex::new(None);

/// Opens the save dialog (server side) and remembers the chosen path for one
/// `save_text`/`save_bytes` call.
#[tauri::command]
fn pick_save(app: AppHandle, default_path: String) -> Result<Option<String>, String> {
    use tauri_plugin_dialog::DialogExt;
    let name = PathBuf::from(&default_path)
        .file_name()
        .map(|n| n.to_string_lossy().into_owned())
        .unwrap_or_else(|| "strataos".into());
    let picked = app
        .dialog()
        .file()
        .set_file_name(name)
        .blocking_save_file();
    let out = picked.as_ref().map(|p| p.to_string());
    *PENDING_SAVE.lock().unwrap() = picked.and_then(|p| p.into_path().ok());
    Ok(out)
}

/// Takes the pending save path: only the path of the last save dialog is
/// accepted, and only once.
fn take_pending_save(path: &str) -> Result<(), String> {
    let mut g = PENDING_SAVE.lock().unwrap();
    match g.take() {
        Some(p) if p == PathBuf::from(path) => Ok(()),
        _ => Err("the path was not chosen in a save dialog".into()),
    }
}

fn tray_png(name: &str) -> Image<'static> {
    let bytes: &'static [u8] = match name {
        "syncing" => include_bytes!("../icons/tray-syncing.png"),
        "error" => include_bytes!("../icons/tray-error.png"),
        "paused" => include_bytes!("../icons/tray-paused.png"),
        "idle-dot" => include_bytes!("../icons/tray-idle-dot.png"),
        "syncing-dot" => include_bytes!("../icons/tray-syncing-dot.png"),
        "error-dot" => include_bytes!("../icons/tray-error-dot.png"),
        "paused-dot" => include_bytes!("../icons/tray-paused-dot.png"),
        _ => include_bytes!("../icons/tray-idle.png"),
    };
    Image::from_bytes(bytes).expect("tray icon")
}

fn show_main(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
    }
}

/// Hands actions to the window (now, and kept for when it loads).
fn dispatch(app: &AppHandle, actions: Vec<Action>) {
    if actions.is_empty() {
        return;
    }
    let show = actions
        .iter()
        .any(|a| !matches!(a, Action::ShareLink { .. }));
    app.state::<Pending>()
        .0
        .lock()
        .unwrap()
        .extend(actions.iter().cloned());
    let _ = app.emit("actions", ());
    if show {
        show_main(app);
    }
}

#[tauri::command]
fn agent_info(state: tauri::State<'_, Arc<AgentState>>) -> Result<AgentInfo, String> {
    if let Some(i) = state.info.lock().unwrap().clone() {
        return Ok(i);
    }
    Err(state
        .error
        .lock()
        .unwrap()
        .clone()
        .unwrap_or_else(|| "starting".into()))
}

#[tauri::command]
fn take_actions(pending: tauri::State<'_, Pending>) -> Vec<Action> {
    std::mem::take(&mut *pending.0.lock().unwrap())
}

#[tauri::command]
fn started_in_background() -> bool {
    logic::is_background(std::env::args())
}

/// What the window tells the tray (texts already translated).
#[derive(Deserialize, Clone, PartialEq, Default)]
#[serde(rename_all = "camelCase", default)]
struct TrayTexts {
    state: String,
    status: String,
    paused: bool,
    pause: String,
    resume: String,
    sync: String,
    web: String,
    open: String,
    quit: String,
    paired: bool,
    /// Problems of the NAS (the badge): count and its line ("" when none).
    count: u32,
    attention: String,
    /// Last backup line ("" without a backup), and the backup's actions.
    backup: String,
    backup_toggle: String,
    backup_now: String,
    /// The song playing ("" when none) and the mini player's actions.
    music: String,
    music_toggle: String,
    music_next: String,
}

fn build_menu(app: &AppHandle, t: &TrayTexts) -> tauri::Result<Menu<tauri::Wry>> {
    let menu = Menu::new(app)?;
    let item = |id: &str, text: &str, enabled: bool| {
        MenuItem::with_id(app, id, text, enabled, None::<&str>)
    };
    let status = if t.status.is_empty() {
        "StrataOS"
    } else {
        &t.status
    };
    menu.append(&item("status", status, false)?)?;
    if !t.attention.is_empty() {
        menu.append(&item("problems", &format!("⚠ {}", t.attention), true)?)?;
    }
    if !t.backup.is_empty() {
        menu.append(&item("backup-status", &t.backup, false)?)?;
    }
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    menu.append(&item("open", or(&t.open, "Open StrataOS"), true)?)?;
    let pause = if t.paused { &t.resume } else { &t.pause };
    menu.append(&item("pause", or(pause, "Pause"), t.paired)?)?;
    menu.append(&item(
        "sync",
        or(&t.sync, "Sync now"),
        t.paired && !t.paused,
    )?)?;
    if !t.backup_toggle.is_empty() {
        menu.append(&item("backup-now", &t.backup_now, t.paired)?)?;
        menu.append(&item("backup-toggle", &t.backup_toggle, t.paired)?)?;
    }
    if !t.music.is_empty() {
        menu.append(&PredefinedMenuItem::separator(app)?)?;
        menu.append(&item("music-title", &format!("♪ {}", t.music), false)?)?;
        menu.append(&item("music-toggle", &t.music_toggle, true)?)?;
        menu.append(&item("music-next", &t.music_next, true)?)?;
    }
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    menu.append(&item(
        "web",
        or(&t.web, "Open the NAS web interface"),
        t.paired,
    )?)?;
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    menu.append(&item("quit", or(&t.quit, "Quit"), true)?)?;
    Ok(menu)
}

fn or<'a>(s: &'a str, default: &'a str) -> &'a str {
    if s.is_empty() {
        default
    } else {
        s
    }
}

/// The number of problems on the app's icon: the dock (macOS) or the
/// launcher (Linux, where supported), the taskbar overlay (Windows).
fn set_app_badge(app: &AppHandle, count: u32) {
    let Some(w) = app.get_webview_window("main") else {
        return;
    };
    #[cfg(target_os = "windows")]
    {
        let dot = (count > 0)
            .then(|| Image::from_bytes(include_bytes!("../icons/overlay-dot.png")).ok())
            .flatten();
        let _ = w.set_overlay_icon(dot);
    }
    #[cfg(not(target_os = "windows"))]
    {
        let _ = w.set_badge_count(logic::badge_count(count));
    }
}

#[tauri::command]
fn tray_update(
    app: AppHandle,
    holder: tauri::State<'_, TrayHolder>,
    t: TrayTexts,
) -> Result<(), String> {
    let mut g = holder.0.lock().unwrap();
    set_app_badge(&app, t.count);
    let Some(tr) = g.as_mut() else { return Ok(()) };
    if tr.last.as_ref() == Some(&t) {
        return Ok(());
    }
    let _ = tr
        .icon
        .set_icon(Some(tray_png(logic::tray_icon_key(&t.state, t.count))));
    let _ = tr.icon.set_tooltip(Some(logic::tray_tooltip(
        &t.status,
        &t.attention,
        &t.backup,
    )));
    if let Ok(menu) = build_menu(&app, &t) {
        let _ = tr.icon.set_menu(Some(menu));
    }
    tr.last = Some(t);
    Ok(())
}

/// The small assistant window (the global shortcut, the tray).
fn open_assistant(app: &AppHandle) {
    if let Some(w) = app.get_webview_window("assistant") {
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
        return;
    }
    let _ = WebviewWindowBuilder::new(app, "assistant", WebviewUrl::App("assistant.html".into()))
        .title("StrataOS")
        .inner_size(440.0, 620.0)
        .min_inner_size(360.0, 420.0)
        .center()
        .build();
}

#[tauri::command]
fn show_assistant(app: AppHandle) {
    open_assistant(&app);
}

/// Sets the global shortcut of the assistant ("" turns it off).
#[tauri::command]
fn set_assistant_shortcut(app: AppHandle, accel: String) -> Result<(), String> {
    use tauri_plugin_global_shortcut::GlobalShortcutExt;
    if !logic::shortcut_ok(&accel) {
        return Err("invalid shortcut".into());
    }
    let gs = app.global_shortcut();
    gs.unregister_all().map_err(|e| e.to_string())?;
    if accel.is_empty() {
        return Ok(());
    }
    gs.register(accel.as_str()).map_err(|e| e.to_string())
}

/// Opens the NAS web interface (through the agent's proxy) in a window.
#[tauri::command]
async fn open_web_window(
    app: AppHandle,
    url: String,
    title: String,
    key: String,
) -> Result<(), String> {
    if !logic::web_window_allowed(&url) {
        return Err("address refused".into());
    }
    let label: String = format!(
        "web-{}",
        key.chars()
            .filter(|c| c.is_ascii_alphanumeric())
            .take(32)
            .collect::<String>()
    );
    if let Some(w) = app.get_webview_window(&label) {
        let _ = w.navigate(url.parse().map_err(|_| "invalid address")?);
        let _ = w.set_focus();
        return Ok(());
    }
    WebviewWindowBuilder::new(
        &app,
        label,
        WebviewUrl::External(url.parse().map_err(|_| "invalid address")?),
    )
    .title(title)
    .inner_size(1280.0, 820.0)
    .min_inner_size(640.0, 420.0)
    .build()
    .map_err(|e| e.to_string())?;
    Ok(())
}

/// Files on demand (Windows): registers the sync root with Explorer
/// (async: WinRT calls off the main thread).
#[tauri::command]
async fn ondemand_register(id: String, path: String, name: String) -> Result<(), String> {
    syncroot::register(&id, &path, &name)
}

#[tauri::command]
async fn ondemand_unregister(id: String) -> Result<(), String> {
    syncroot::unregister(&id)
}

#[tauri::command]
fn integration_status() -> integration::Status {
    integration::status()
}

#[tauri::command]
fn integration_set(on: bool, labels: integration::Labels) -> Result<(), String> {
    integration::set(on, &labels)
}

/// Writes a text chosen by the user to the file chosen in the save dialog
/// opened by `pick_save` (recovery keys).
#[tauri::command]
fn save_text(path: String, text: String) -> Result<(), String> {
    take_pending_save(&path)?;
    std::fs::write(&path, text).map_err(|e| e.to_string())
}

/// Writes a file fetched by the window (an earlier version of a NAS file)
/// to the path chosen in the save dialog opened by `pick_save`.
#[tauri::command]
fn save_bytes(path: String, data: Vec<u8>) -> Result<(), String> {
    take_pending_save(&path)?;
    std::fs::write(&path, data).map_err(|e| e.to_string())
}

#[tauri::command]
fn quit(app: AppHandle) {
    app.exit(0);
}

fn build_tray(app: &AppHandle) -> tauri::Result<Tray> {
    let menu = build_menu(app, &TrayTexts::default())?;
    let icon = TrayIconBuilder::with_id("main")
        .icon(tray_png("idle"))
        .tooltip("StrataOS")
        .menu(&menu)
        .show_menu_on_left_click(cfg!(target_os = "macos"))
        .on_menu_event(|app, ev| match ev.id().as_ref() {
            "open" => show_main(app),
            "quit" => app.exit(0),
            id => {
                // Pause, sync, backup, music, web interface, problems: the
                // window knows the accounts.
                let _ = app.emit("tray", id.to_string());
                if id == "web" || id == "problems" {
                    show_main(app);
                }
            }
        })
        .on_tray_icon_event(|tray, ev| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = ev
            {
                if !cfg!(target_os = "macos") {
                    show_main(tray.app_handle());
                }
            }
        })
        .build(app)?;
    Ok(Tray { icon, last: None })
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let state = Arc::new(AgentState::default());
    let app = tauri::Builder::default()
        // First: a second launch hands its arguments (menus of the file
        // manager, pairing links) to the running app and quits.
        .plugin(tauri_plugin_single_instance::init(|app, argv, _cwd| {
            let actions = logic::actions_from_args(argv);
            if actions.is_empty() {
                show_main(app);
            } else {
                dispatch(app, actions);
            }
        }))
        .plugin(tauri_plugin_deep_link::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_process::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler(|app, _shortcut, ev| {
                    if ev.state == tauri_plugin_global_shortcut::ShortcutState::Pressed {
                        open_assistant(app);
                    }
                })
                .build(),
        )
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            Some(vec!["--background"]),
        ))
        .manage(state.clone())
        .manage(Pending::default())
        .manage(TrayHolder(Mutex::new(None)))
        .invoke_handler(tauri::generate_handler![
            agent_info,
            take_actions,
            started_in_background,
            tray_update,
            open_web_window,
            integration_status,
            integration_set,
            ondemand_register,
            ondemand_unregister,
            pick_save,
            save_text,
            save_bytes,
            show_assistant,
            set_assistant_shortcut,
            quit
        ])
        .setup(|app| {
            let handle = app.handle().clone();
            agent::supervise(handle.clone());
            match build_tray(&handle) {
                Ok(t) => *app.state::<TrayHolder>().0.lock().unwrap() = Some(t),
                Err(e) => eprintln!("tray: {e}"), // some Linux desktops have no tray: the window stays
            }
            // Pairing links (strataos://pair?…) opened while running.
            let h = handle.clone();
            app.deep_link().on_open_url(move |ev| {
                let actions = ev
                    .urls()
                    .into_iter()
                    .map(|u| logic::action_from_url(u.as_str()))
                    .collect();
                dispatch(&h, actions);
            });
            #[cfg(any(target_os = "linux", all(debug_assertions, windows)))]
            {
                let _ = app.deep_link().register_all();
            }
            let mut first = logic::actions_from_args(std::env::args());
            if let Ok(Some(urls)) = app.deep_link().get_current() {
                for u in urls {
                    let a = logic::action_from_url(u.as_str());
                    if !first.contains(&a) {
                        first.push(a);
                    }
                }
            }
            app.state::<Pending>().0.lock().unwrap().extend(first);
            let background = logic::is_background(std::env::args());
            let has_tray = app.state::<TrayHolder>().0.lock().unwrap().is_some();
            if !background || !has_tray {
                show_main(&handle);
            }
            Ok(())
        })
        .on_window_event(|w, ev| {
            // Closing the main window keeps the app in the tray.
            if let WindowEvent::CloseRequested { api, .. } = ev {
                if w.label() == "main"
                    && w.app_handle()
                        .state::<TrayHolder>()
                        .0
                        .lock()
                        .unwrap()
                        .is_some()
                {
                    api.prevent_close();
                    let _ = w.hide();
                }
            }
        })
        .build(tauri::generate_context!())
        .expect("error while building the app");
    app.run(move |handle, ev| match ev {
        RunEvent::ExitRequested { api, code, .. } => {
            // The last window closed: stay in the tray (quit comes from its menu).
            if code.is_none() && handle.state::<TrayHolder>().0.lock().unwrap().is_some() {
                api.prevent_exit();
            }
        }
        RunEvent::Exit => agent::stop(&state),
        #[cfg(target_os = "macos")]
        RunEvent::Reopen { .. } => show_main(handle),
        _ => {}
    });
}
