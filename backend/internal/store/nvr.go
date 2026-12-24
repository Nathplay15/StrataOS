package store

import "time"

// NVR is the video surveillance of the Surveillance app. Nothing runs until
// a camera is added.
type NVR struct {
	// Folder receives the recordings of the built-in recorder (one subfolder
	// per camera) and Frigate's when it is installed from the app.
	Folder string `json:"folder,omitempty"`
	// AlertMinutes: a camera unreachable this long is notified (0 = 5).
	AlertMinutes int `json:"alertMinutes,omitempty"`
	// SegmentSeconds: length of the recorded files (0 = 10 minutes; API only, for tests).
	SegmentSeconds int `json:"segmentSeconds,omitempty"`
	// Event clips: around each motion event of the built-in engine, a clip is
	// cut from the recordings (ClipPre/ClipPost seconds before/after, 0 = 10,
	// at most 120) and kept ClipKeepDays days (0 = 30) in the "clips"
	// subfolder of the camera.
	ClipPre      int          `json:"clipPre,omitempty"`
	ClipPost     int          `json:"clipPost,omitempty"`
	ClipKeepDays int          `json:"clipKeepDays,omitempty"`
	Cameras      []*Camera    `json:"cameras,omitempty"`
	Frigate      FrigateState `json:"frigate,omitzero"`
	// TVAlerts: a person or a vehicle seen by the local detection is shown
	// on the TV menu (a small notification with the picture).
	TVAlerts bool `json:"tvAlerts,omitempty"`
	// DetectLight limits the local detection to one thread, at most one
	// picture every 10 s, and none when the processor is already busy (0.21).
	DetectLight bool `json:"detectLight,omitempty"`
	// Rules are the alert rules of the local detection ("someone at the
	// door between 22:00 and 07:00"). A camera with rules notifies only the
	// events one of them matches; without, every person, vehicle or animal.
	Rules []*DetectRule `json:"rules,omitempty"`
	// Faces turns face recognition on (opt-in, 0.21), for the cameras with
	// Camera.Faces. The faces and names live in /var/lib/strata/faces
	// (internal/camfaces), never in the state, its backups or elsewhere;
	// turning it off deletes them.
	Faces bool `json:"faces,omitempty"`
}

// DetectRule is an alert rule of the local detection.
type DetectRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"` // the title of the notification ("Someone at the door"); "" = the default one
	Enabled bool   `json:"enabled"`
	Camera  string `json:"camera,omitempty"` // camera id; "" = every camera
	// Objects: person, vehicle, animal (at least one).
	Objects []string `json:"objects"`
	// Zones limits the rule to rectangles of the picture (one camera only),
	// same JSON as Camera.Zones; empty = the whole picture.
	Zones string `json:"zones,omitempty"`
	// From and To ("22:00", "07:00") limit the rule to those hours, across
	// midnight when To is before From; both empty = all day.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Days (0 = Sunday … 6) the rule starts on; empty = every day.
	Days []int `json:"days,omitempty"`
	// Who: "" anyone, "unknown" only people the face recognition does not know.
	Who string `json:"who,omitempty"`
}

// Camera is a network camera. The credentials are kept apart from the URLs
// and never sent back to the browser.
type Camera struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`              // main stream (recorded), without credentials
	SubURL   string `json:"subUrl,omitempty"` // optional low resolution stream (live view, detection)
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Enabled  bool   `json:"enabled"`
	// Engine records the camera: "" (built-in recorder) or "frigate".
	Engine string `json:"engine,omitempty"`
	// Motion turns on movement detection (built-in engine): one notification
	// with a picture per event, at most every 90 s.
	Motion bool `json:"motion,omitempty"`
	// Zones limits the detection to rectangles of the picture, as JSON
	// ([{"x":0.1,"y":0.2,"w":0.5,"h":0.6}], fractions of the size); empty =
	// the whole picture (roadmap 0.15, detection zones).
	Zones string `json:"zones,omitempty"`
	Audio bool   `json:"audio,omitempty"` // built-in recorder: keep the sound (re-encoded to AAC)
	// Faces turns face recognition on for this camera (with NVR.Faces);
	// turning it off deletes the faces learned from it.
	Faces bool `json:"faces,omitempty"`
	// Retention: days kept and total size in GB (0 = no limit).
	KeepDays  int       `json:"keepDays,omitempty"`
	MaxGB     float64   `json:"maxGb,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// FrigateState holds the options of the Frigate engine.
type FrigateState struct {
	// Detector: "" (auto) | cpu | openvino | edgetpu.
	Detector string   `json:"detector,omitempty"`
	Objects  []string `json:"objects,omitempty"` // tracked objects (default: person, car)
	// Notify sends a notification on new events, at most one per camera every
	// NotifyMinutes (0 = 10).
	Notify        bool `json:"notify,omitempty"`
	NotifyMinutes int  `json:"notifyMinutes,omitempty"`
}
