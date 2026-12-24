package store

// HDMIConsole is the graphical menu StrataOS shows on a TV plugged to its
// HDMI output (a kiosk browser on the connected display). The zero value is
// the default: the menu runs whenever a display is connected.
type HDMIConsole struct {
	// Off disables the HDMI menu (the output stays dark).
	Off bool `json:"off,omitempty"`
	// Decided: an administrator chose, so the menu is not left on by default.
	Decided bool `json:"decided,omitempty"`
	// Account: the TV shows the cinema library of this account (what it may
	// read, its rating cap), read-only. Empty: the TV shows nothing.
	Account string `json:"account,omitempty"`
	// Remote: accounts besides administrators that may drive the TV menu.
	Remote []string `json:"remote,omitempty"`
	// CEC: the TV's own remote and power, through HDMI-CEC.
	CEC HDMICEC `json:"cec,omitzero"`
	// Saver: what the screen saver of the TV shows.
	Saver HDMISaver `json:"saver,omitzero"`
	// Apps: the apps row of the TV home screen (0.17).
	Apps HDMIApps `json:"apps,omitzero"`
	// Resolution of the menu (0.21): "" automatic (1920x1080 on a bigger
	// TV), "native" (the TV's own) or a mode "WxH".
	Resolution string `json:"resolution,omitempty"`
	// Announced: the screens (maker, name, connector) the administrators
	// were already told about, so a TV plugged in again is not announced
	// twice.
	Announced []string `json:"announced,omitempty"`
	// NoPairFromTV: Bluetooth accessories are paired from the web
	// interface only (from the TV with its remote too, by default).
	NoPairFromTV bool `json:"noPairFromTv,omitempty"`
	// RemoteKeysOff: the NAS does not read the infrared, USB and Bluetooth
	// remotes itself (their keys reach the menu as a keyboard's).
	RemoteKeysOff bool `json:"remoteKeysOff,omitempty"`
}

// HDMIApps is the apps row of the TV home screen. Until an administrator
// (or the TV's own store) changes it, a default row is shown.
type HDMIApps struct {
	Set bool      `json:"set,omitempty"`
	Row []HDMIApp `json:"row,omitempty"`
	// Android: the Android apps (Waydroid, experimental) are turned on.
	Android bool `json:"android,omitempty"`
	// NoCatalogUpdate: the list of apps is not updated automatically (it is
	// by default, from the StrataOS website, signed).
	NoCatalogUpdate bool `json:"noCatalogUpdate,omitempty"`
	// AutoComponents: Kodi, RetroArch and Android (the TV components)
	// are updated by themselves when APT has newer packages.
	AutoComponents bool `json:"autoComponents,omitempty"`
	// NoFlatpakUpdate: the apps from Flathub are not updated by themselves
	// (they are by default, every day, signatures checked).
	NoFlatpakUpdate bool `json:"noFlatpakUpdate,omitempty"`
	// NoFlatpakFromTV: the TV's store cannot install or remove apps from
	// Flathub (it can by default, from the curated list only, never in a
	// kids profile).
	NoFlatpakFromTV bool `json:"noFlatpakFromTv,omitempty"`
}

// HDMIApp is one app of the row, in order.
type HDMIApp struct {
	// ID: an app of the TV catalog, "android:<package>" or
	// "flatpak:<Flathub app id>".
	ID string `json:"id"`
	// Hidden: accounts that do not see it when the TV shows their library.
	Hidden []string `json:"hidden,omitempty"`
	// Server: the address of a media server the NAS does not run itself.
	Server string `json:"server,omitempty"`
}

// HDMICEC: the zero value reads the keys of the TV remote and never switches
// the TV on or off by itself (that could wake a TV at night after a restart).
type HDMICEC struct {
	// KeysOff: the TV remote does not drive the menu.
	KeysOff bool `json:"keysOff,omitempty"`
	// Wake: switch the TV on, to the NAS input, when the menu starts or a
	// video is sent to the TV.
	Wake bool `json:"wake,omitempty"`
	// StandbyMinutes: put the TV in standby after the screen saver has run
	// this long (0: never).
	StandbyMinutes int `json:"standbyMinutes,omitempty"`
}

// HDMISaver: the extras of the screen saver. The zero value shows the clock,
// the weather (once a place is chosen) and the QR code of the phone remote.
type HDMISaver struct {
	ClockOff bool `json:"clockOff,omitempty"`
	// Clock12: the clock in 12 hours with AM/PM (24 hours otherwise).
	Clock12    bool `json:"clock12,omitempty"`
	WeatherOff bool `json:"weatherOff,omitempty"`
	QROff      bool `json:"qrOff,omitempty"`
	// Place of the weather: a name for people and its coordinates.
	Place string  `json:"place,omitempty"`
	Lat   float64 `json:"lat,omitempty"`
	Lon   float64 `json:"lon,omitempty"`
	// Fahrenheit: temperatures in °F (°C otherwise).
	Fahrenheit bool `json:"fahrenheit,omitempty"`
	// WeatherURL: an Open-Meteo compatible forecast address (a self-hosted
	// Open-Meteo); empty: api.open-meteo.com.
	WeatherURL string `json:"weatherUrl,omitempty"`
}
