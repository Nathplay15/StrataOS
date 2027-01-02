// Where each former Settings card and each former Control Panel page lives
// in the Control Panel tree (desktop/suites/control.tsx). No imports, so it
// is unit tested as it is (places.test.ts).

export interface Place {
  /** Section id of the Control Panel module ("home" for its landing page). */
  module: string;
  /** Tab of the module, when it has tabs. */
  tab?: string;
}

/** The card ids of the classic Settings page (links /system/settings#id,
 *  the search, the security advisor) and their module. */
export const CARD_PLACE: Record<string, Place> = {
  "settings-advanced-features": { module: "home" },
  "settings-experimental": { module: "about", tab: "general" },
  "settings-time": { module: "time" },
  "settings-console": { module: "tv", tab: "output" },
  "settings-hdmi": { module: "tv", tab: "output" },
  "settings-tv-apps": { module: "tv", tab: "apps" },
  "settings-tv-flathub": { module: "tv", tab: "apps" },
  "settings-tv-profiles": { module: "tv", tab: "profiles" },
  "settings-tv-cec": { module: "tv", tab: "remote" },
  "settings-tv-accessories": { module: "tv", tab: "remote" },
  "settings-tv-saver": { module: "tv", tab: "saver" },
  "settings-configbackup": { module: "updates", tab: "backup" },
  "settings-email": { module: "notifications" },
  "settings-notifications": { module: "notifications" },
  "settings-security": { module: "security", tab: "general" },
  "settings-login-page": { module: "security", tab: "general" },
  "settings-2fa": { module: "security", tab: "accounts" },
  "settings-https": { module: "security", tab: "certificates" },
  "settings-smb": { module: "fileservices", tab: "smb" },
  "settings-sso": { module: "directory", tab: "providers" },
  "settings-performance": { module: "indexing" },
  "settings-monitoring": { module: "about", tab: "monitoring" },
  "settings-components": { module: "about", tab: "components" },
  "settings-stt": { module: "appsettings", tab: "stt" },
  "settings-assistant": { module: "appsettings", tab: "assistant" },
  "settings-subtitles": { module: "appsettings", tab: "subtitles" },
  "settings-office": { module: "appsettings", tab: "office" },
};

/** Former Control Panel pages that became a tab of a module: their route
 *  (kept, hidden from the side menu) opens the module on that tab. */
export const ALIAS_PLACE: Record<string, Place> = {
  energy: { module: "hardware", tab: "power" },
  ups: { module: "hardware", tab: "ups" },
  guard: { module: "security", tab: "blocking" },
  sso: { module: "directory", tab: "apps" },
};

/** The module (and tab) of a card id, if it is one of the Settings cards. */
export const placeOfCard = (id: string | undefined): Place | undefined => (id ? CARD_PLACE[id] : undefined);
