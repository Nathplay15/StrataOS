//! Pure logic of the shell, kept apart for unit tests: the agent's first
//! line, the actions given on the command line (Explorer and Finder menus,
//! pairing links), the addresses a web window may open.

use serde::{Deserialize, Serialize};

/// First line printed by `strataos-sync agent`.
#[derive(Debug, Deserialize, PartialEq)]
pub struct Handshake {
    pub agent: u32,
    pub port: u16,
    #[serde(default)]
    pub version: String,
}

/// Reads the agent's first line ("{"agent":1,"port":N}").
pub fn parse_handshake(line: &str) -> Option<Handshake> {
    let h: Handshake = serde_json::from_str(line.trim()).ok()?;
    if h.agent != 1 || h.port == 0 {
        return None;
    }
    Some(h)
}

/// A random token for the agent's API (hex, 48 characters).
pub fn new_token() -> String {
    use rand::Rng;
    let mut b = [0u8; 24];
    rand::rng().fill_bytes(&mut b);
    hex::encode(b)
}

/// Something the app was asked to do from outside: a menu of the file
/// manager, a pairing link.
#[derive(Debug, Clone, Serialize, PartialEq)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum Action {
    ShareLink {
        path: String,
    },
    OpenOnNas {
        path: String,
    },
    /// Lock or unlock the file on the NAS (its lock dialog in Files).
    LockOnNas {
        path: String,
    },
    /// Files on demand (Linux menus): keep on this device / free up space.
    Pin {
        path: String,
        pinned: bool,
    },
    DeepLink {
        url: String,
    },
}

/// Reads the actions of a command line (the program name first).
pub fn actions_from_args<I: IntoIterator<Item = String>>(args: I) -> Vec<Action> {
    let mut out = Vec::new();
    let mut it = args.into_iter().skip(1);
    while let Some(a) = it.next() {
        match a.as_str() {
            "--share-link" | "--open-on-nas" | "--lock-on-nas" => {
                if let Some(p) = it.next() {
                    if p.is_empty() {
                        continue;
                    }
                    out.push(path_action(&a, p));
                }
            }
            "--keep-here" | "--free-up" => {
                if let Some(p) = it.next().filter(|p| !p.is_empty()) {
                    out.push(Action::Pin {
                        path: p,
                        pinned: a == "--keep-here",
                    });
                }
            }
            _ if a.starts_with("strataos://") => out.push(action_from_url(&a)),
            _ => {}
        }
    }
    out
}

/// The action of a file manager menu, by its flag or link name.
fn path_action(kind: &str, path: String) -> Action {
    match kind.trim_start_matches("--") {
        "share-link" => Action::ShareLink { path },
        "lock-on-nas" => Action::LockOnNas { path },
        _ => Action::OpenOnNas { path },
    }
}

/// Reads a strataos:// link: the Finder menu (macOS Finder Sync extension)
/// opens strataos://share-link?path=…, strataos://open-on-nas?path=… and
/// strataos://lock-on-nas?path=…; any other link goes to the window as it
/// is (pairing links).
pub fn action_from_url(u: &str) -> Action {
    if let Ok(url) = url::Url::parse(u) {
        let kind = url.host_str().unwrap_or_default();
        if kind == "share-link" || kind == "open-on-nas" || kind == "lock-on-nas" {
            let path = url
                .query_pairs()
                .find(|(k, _)| k == "path")
                .map(|(_, v)| v.into_owned())
                .unwrap_or_default();
            if !path.is_empty() {
                return path_action(kind, path);
            }
        }
    }
    Action::DeepLink { url: u.to_string() }
}

/// Whether the app was started at login (hidden window).
pub fn is_background<I: IntoIterator<Item = String>>(args: I) -> bool {
    args.into_iter().any(|a| a == "--background")
}

/// A web window only opens the agent's own proxy (127.0.0.1): never
/// another site with the app's privileges.
pub fn web_window_allowed(u: &str) -> bool {
    match url::Url::parse(u) {
        Ok(p) => {
            p.scheme() == "http"
                && p.host_str() == Some("127.0.0.1")
                && p.port().is_some()
                && p.username().is_empty()
                && p.password().is_none()
        }
        Err(_) => false,
    }
}

/// The app's own windows (bundled pages): only they call the app's
/// commands. The web interface windows show pages served by the NAS.
pub fn own_window(label: &str) -> bool {
    label == "main" || label == "assistant"
}

/// Icon shown by the tray for a state sent by the window.
pub fn tray_icon_name(state: &str) -> &'static str {
    match state {
        "syncing" => "syncing",
        "error" => "error",
        "paused" => "paused",
        _ => "idle",
    }
}

/// Icon of the tray: the sync state, with a red dot when the NAS has
/// problems (count > 0).
pub fn tray_icon_key(state: &str, count: u32) -> &'static str {
    match (tray_icon_name(state), count > 0) {
        ("syncing", true) => "syncing-dot",
        ("error", true) => "error-dot",
        ("paused", true) => "paused-dot",
        ("idle", true) => "idle-dot",
        (n, false) => n,
        _ => "idle",
    }
}

/// Tooltip of the tray icon: the sync status, then the things to look at
/// on the NAS, the NAS in a line (free space, RAID, last backup) and the
/// backup of this computer, when there are.
pub fn tray_tooltip(status: &str, attention: &str, nas: &str, backup: &str) -> String {
    let mut s = format!("StrataOS · {status}");
    for line in [attention, nas, backup] {
        if !line.is_empty() {
            s.push('\n');
            s.push_str(line);
        }
    }
    s
}

/// A tooltip cut to max UTF-16 units (Windows keeps 127 in the tray):
/// whole lines first, then the last line with "…".
#[cfg_attr(not(target_os = "windows"), allow(dead_code))]
pub fn tooltip_fit(s: &str, max: usize) -> String {
    let len = |x: &str| x.encode_utf16().count();
    if len(s) <= max {
        return s.to_string();
    }
    let mut out = String::new();
    for line in s.split('\n') {
        let sep = if out.is_empty() { "" } else { "\n" };
        if len(&out) + len(sep) + len(line) <= max {
            out.push_str(sep);
            out.push_str(line);
            continue;
        }
        let room = max.saturating_sub(len(&out) + len(sep) + 1);
        if room >= 8 {
            out.push_str(sep);
            let mut used = 0;
            for c in line.chars() {
                if used + c.len_utf16() > room {
                    break;
                }
                used += c.len_utf16();
                out.push(c);
            }
            out.push('…');
        }
        break;
    }
    out
}

/// The badge of the app icon (macOS dock, Linux launchers): none at zero.
/// (Windows shows an overlay icon instead.)
#[cfg_attr(target_os = "windows", allow(dead_code))]
pub fn badge_count(count: u32) -> Option<i64> {
    (count > 0).then_some(i64::from(count))
}

/// A global shortcut the app accepts for the assistant: at least one of
/// Ctrl, Alt, Super/Cmd (Shift alone would take a plain character), then
/// one key. "" turns it off.
pub fn shortcut_ok(accel: &str) -> bool {
    if accel.is_empty() {
        return true;
    }
    let parts: Vec<&str> = accel.split('+').map(str::trim).collect();
    if parts.len() < 2 || parts.iter().any(|p| p.is_empty()) {
        return false;
    }
    let (key, mods) = parts.split_last().unwrap();
    let strong = [
        "ctrl",
        "control",
        "alt",
        "option",
        "super",
        "cmd",
        "command",
        "commandorcontrol",
        "cmdorctrl",
        "meta",
    ];
    let known = |m: &str| strong.contains(&m) || m == "shift";
    mods.iter().all(|m| known(&m.to_ascii_lowercase()))
        && mods
            .iter()
            .any(|m| strong.contains(&m.to_ascii_lowercase().as_str()))
        && !known(&key.to_ascii_lowercase())
}

/// Converts the Debian version of the VERSION file to the version of the
/// app (semver: "0.11.0~beta.1" becomes "0.11.0-beta.1").
#[allow(dead_code)]
pub fn semver_of(debian: &str) -> String {
    debian.trim().replace('~', "-")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn web_windows_call_no_command() {
        assert!(own_window("main"));
        assert!(own_window("assistant"));
        assert!(!own_window("web-abc123"));
        assert!(!own_window(""));
    }

    fn args(l: &[&str]) -> Vec<String> {
        l.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn handshake() {
        assert_eq!(
            parse_handshake("{\"agent\":1,\"port\":4567,\"version\":\"0.11.0\"}\n"),
            Some(Handshake {
                agent: 1,
                port: 4567,
                version: "0.11.0".into()
            })
        );
        assert_eq!(parse_handshake("{\"agent\":2,\"port\":4567}"), None);
        assert_eq!(parse_handshake("{\"agent\":1,\"port\":0}"), None);
        assert_eq!(parse_handshake("2026/11/05 log line"), None);
    }

    #[test]
    fn token() {
        let a = new_token();
        assert_eq!(a.len(), 48);
        assert_ne!(a, new_token());
        assert!(a.chars().all(|c| c.is_ascii_hexdigit()));
    }

    #[test]
    fn actions() {
        let got = actions_from_args(args(&[
            "strataos-desktop",
            "--share-link",
            "/home/a/Docs/x y.txt",
            "--background",
            "--open-on-nas",
            "C:\\Users\\a\\Docs",
            "strataos://pair?url=https%3A%2F%2Fnas&code=1",
            "--lock-on-nas",
            "/home/a/Docs/budget.ods",
            "--share-link",
        ]));
        assert_eq!(
            got,
            vec![
                Action::ShareLink {
                    path: "/home/a/Docs/x y.txt".into()
                },
                Action::OpenOnNas {
                    path: "C:\\Users\\a\\Docs".into()
                },
                Action::DeepLink {
                    url: "strataos://pair?url=https%3A%2F%2Fnas&code=1".into()
                },
                Action::LockOnNas {
                    path: "/home/a/Docs/budget.ods".into()
                },
            ]
        );
        assert!(actions_from_args(args(&["x", "strataos://pair"])).len() == 1);
        assert!(actions_from_args(args(&["strataos://pair"])).is_empty()); // the program name
        assert!(is_background(args(&["x", "--background"])));
        assert!(!is_background(args(&["x"])));
    }

    #[test]
    fn finder_links() {
        assert_eq!(
            action_from_url("strataos://share-link?path=/Users/a/Sync/r%26d%2B1%20x.pdf"),
            Action::ShareLink {
                path: "/Users/a/Sync/r&d+1 x.pdf".into()
            }
        );
        assert_eq!(
            action_from_url("strataos://open-on-nas?path=/Users/a/Sync"),
            Action::OpenOnNas {
                path: "/Users/a/Sync".into()
            }
        );
        assert_eq!(
            action_from_url("strataos://lock-on-nas?path=/Users/a/Sync/budget.ods"),
            Action::LockOnNas {
                path: "/Users/a/Sync/budget.ods".into()
            }
        );
        for u in [
            "strataos://lock-on-nas?path=",
            "strataos://share-link",
            "strataos://share-link?path=",
            "strataos://pair?code=1",
        ] {
            assert_eq!(action_from_url(u), Action::DeepLink { url: u.into() });
        }
    }

    #[test]
    fn json_of_actions() {
        let v = serde_json::to_string(&Action::OpenOnNas { path: "/a".into() }).unwrap();
        assert_eq!(v, "{\"kind\":\"openOnNas\",\"path\":\"/a\"}");
        let v = serde_json::to_string(&Action::LockOnNas { path: "/a".into() }).unwrap();
        assert_eq!(v, "{\"kind\":\"lockOnNas\",\"path\":\"/a\"}");
    }

    #[test]
    fn web_windows() {
        assert!(web_window_allowed(
            "http://127.0.0.1:5123/__strataos/enter?k=ab"
        ));
        assert!(!web_window_allowed("https://127.0.0.1:5123/"));
        assert!(!web_window_allowed("http://127.0.0.1/"));
        assert!(!web_window_allowed("http://localhost:5123/"));
        assert!(!web_window_allowed("http://127.0.0.1.evil.example:80/"));
        assert!(!web_window_allowed("http://user@127.0.0.1:5123/"));
        assert!(!web_window_allowed("javascript:alert(1)"));
    }

    #[test]
    fn tray_and_version() {
        assert_eq!(tray_icon_name("syncing"), "syncing");
        assert_eq!(tray_icon_name("whatever"), "idle");
        assert_eq!(semver_of("0.11.0~beta.1\n"), "0.11.0-beta.1");
    }

    #[test]
    fn badge_and_tooltip() {
        assert_eq!(tray_icon_key("idle", 0), "idle");
        assert_eq!(tray_icon_key("idle", 2), "idle-dot");
        assert_eq!(tray_icon_key("syncing", 1), "syncing-dot");
        assert_eq!(tray_icon_key("whatever", 1), "idle-dot");
        assert_eq!(tray_icon_key("error", 0), "error");
        assert_eq!(badge_count(0), None);
        assert_eq!(badge_count(3), Some(3));
        assert_eq!(
            tray_tooltip("Up to date", "", "", ""),
            "StrataOS · Up to date"
        );
        assert_eq!(
            tray_tooltip(
                "Up to date",
                "2 things to look at",
                "1.2 TB free · RAID degraded · NAS backed up 3 h ago",
                "Last backup: 10 min ago"
            ),
            "StrataOS · Up to date\n2 things to look at\n1.2 TB free · RAID degraded · NAS backed up 3 h ago\nLast backup: 10 min ago"
        );
        assert_eq!(
            tray_tooltip("Paused", "", "", "Last backup: today"),
            "StrataOS · Paused\nLast backup: today"
        );
    }

    #[test]
    fn tooltip_fits() {
        assert_eq!(tooltip_fit("short", 127), "short");
        let long = format!("StrataOS · Up to date\n2 things\n{}", "x".repeat(200));
        let got = tooltip_fit(&long, 127);
        assert!(got.encode_utf16().count() <= 127, "{got}");
        assert!(got.starts_with("StrataOS · Up to date\n2 things\nxxx"));
        assert!(got.ends_with('…'));
        // A line that cannot show a useful part is left out.
        assert_eq!(tooltip_fit("abcdef\nghijklmnopqrstuvwxyz", 10), "abcdef");
    }

    #[test]
    fn shortcuts() {
        for ok in [
            "",
            "CommandOrControl+Shift+Space",
            "Alt+Space",
            "Super+A",
            "Ctrl+Alt+K",
        ] {
            assert!(shortcut_ok(ok), "{ok}");
        }
        for bad in [
            "A",
            "Shift+A",
            "Ctrl+",
            "+A",
            "Ctrl+Shift",
            "Hyper+A",
            "Ctrl++A",
        ] {
            assert!(!shortcut_ok(bad), "{bad}");
        }
    }

    #[test]
    fn pin_actions() {
        assert_eq!(
            actions_from_args(args(&[
                "app",
                "--keep-here",
                "/h/S/a",
                "--free-up",
                "/h/S/b",
                "--free-up"
            ])),
            vec![
                Action::Pin {
                    path: "/h/S/a".into(),
                    pinned: true
                },
                Action::Pin {
                    path: "/h/S/b".into(),
                    pinned: false
                },
            ]
        );
    }
}
