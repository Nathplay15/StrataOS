// Package waydroid runs Android apps on the TV with Waydroid (0.17,
// experimental): the checks that say whether this NAS can (64-bit, 3 GB of
// memory or more, the kernel's binder, a Wayland compositor for the TV),
// and the commands the HDMI runner uses to start Android on demand and stop
// it afterwards, so that it uses no memory while nobody watches.
//
// Android runs the LineageOS image of Waydroid without Google apps; apps
// come from F-Droid or an APK file of the NAS. There is no Play Store and
// no certification trick: Netflix, Prime Video and Disney+ usually refuse
// to run there (uncertified device), their web apps are used instead.
package waydroid

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// MinMemKB is the memory required: "3 GB" machines report a little less
// than 3 GiB (memory reserved by the firmware and the GPU).
const MinMemKB = 2_750_000

// DataDir keeps the state StrataOS writes for Android (APKs waiting to be
// installed, the list of apps).
var DataDir = "/var/lib/strata/waydroid"

// Env is what the checks read (functions so the tests can fake a machine).
type Env struct {
	Arch     string
	MemKB    func() int64
	Binder   func() bool // binderfs or the binder_linux module
	Has      func(cmd string) bool
	RenderDR func() bool // a GPU render node (/dev/dri/renderD*)
	Inited   func() bool // the Android image was downloaded (waydroid init)
}

// System is the real machine.
func System() Env {
	return Env{
		Arch:  runtime.GOARCH,
		MemKB: memTotal,
		Binder: func() bool {
			return binderAvailable("/proc/filesystems", "/lib/modules/"+kernelRelease())
		},
		Has: func(c string) bool { _, err := exec.LookPath(c); return err == nil },
		RenderDR: func() bool {
			m, _ := filepath.Glob("/dev/dri/renderD*")
			return len(m) > 0
		},
		Inited: func() bool {
			_, err := os.Stat("/var/lib/waydroid/images/system.img")
			return err == nil
		},
	}
}

func memTotal() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
			n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			return n
		}
	}
	return 0
}

func kernelRelease() string {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.TrimSpace(string(b))
}

// binderAvailable: binderfs registered, or a binder module to load.
func binderAvailable(filesystems, modules string) bool {
	if b, err := os.ReadFile(filesystems); err == nil && regexp.MustCompile(`(?m)\bbinder\s*$`).Match(b) {
		return true
	}
	found := false
	_ = filepath.WalkDir(modules, func(p string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "binder_linux.ko") {
			found = true
		}
		return nil
	})
	return found
}

// Check is one prerequisite.
type Check struct {
	ID string `json:"id"`
	OK bool   `json:"ok"`
	// Hardware: a failed check that installing cannot fix (the NAS
	// cannot run Android at all).
	Hardware bool `json:"hardware"`
	// Detail: the value found (memory in GB, architecture).
	Detail string `json:"detail,omitempty"`
}

// Checks lists the prerequisites, in the order the interface shows them:
// arch, memory, binder (hardware), then waydroid, compositor, image
// (installed by the component), and gpu (advice: Android draws in
// software without one, slowly).
func Checks(e Env) []Check {
	mem := e.MemKB()
	return []Check{
		{ID: "arch", OK: e.Arch == "amd64" || e.Arch == "arm64", Hardware: true, Detail: e.Arch},
		{ID: "memory", OK: mem >= MinMemKB, Hardware: true, Detail: strconv.FormatFloat(float64(mem)/1e6, 'f', 1, 64)},
		{ID: "binder", OK: e.Binder(), Hardware: true},
		{ID: "waydroid", OK: e.Has("waydroid")},
		{ID: "compositor", OK: e.Has("cage") && e.Has("seatd")},
		{ID: "image", OK: e.Inited()},
		{ID: "gpu", OK: e.RenderDR()},
	}
}

// HardwareOK: nothing in the way that installing cannot fix.
func HardwareOK(cs []Check) bool {
	for _, c := range cs {
		if c.Hardware && !c.OK {
			return false
		}
	}
	return true
}

// Ready: everything installed (the GPU is advice only).
func Ready(cs []Check) bool {
	for _, c := range cs {
		if c.ID != "gpu" && !c.OK {
			return false
		}
	}
	return true
}

// Refusal is the plain sentence for the first hardware check that fails
// ("" when none does).
func Refusal(cs []Check) string {
	for _, c := range cs {
		if !c.Hardware || c.OK {
			continue
		}
		switch c.ID {
		case "arch":
			return "Android apps need a 64-bit processor (amd64 or arm64)"
		case "memory":
			return "Android apps need 3 GB of memory or more (a Raspberry Pi 3 cannot)"
		case "binder":
			return "this system's kernel has no binder support, which Android needs"
		}
	}
	return ""
}

var pkgRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// App is an Android app installed in Waydroid.
type App struct {
	Name    string `json:"name"`
	Package string `json:"package"`
}

// ParseApps reads "waydroid app list" (Name:/packageName: blocks). The
// system's own apps are left out.
func ParseApps(out string) []App {
	var apps []App
	var cur App
	flush := func() {
		if cur.Package != "" && pkgRe.MatchString(cur.Package) && !hidden(cur.Package) {
			if cur.Name == "" {
				cur.Name = cur.Package
			}
			if len([]rune(cur.Name)) > 60 {
				cur.Name = string([]rune(cur.Name)[:60])
			}
			apps = append(apps, cur)
		}
		cur = App{}
	}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if v, ok := strings.CutPrefix(l, "Name:"); ok {
			flush()
			cur.Name = strings.Map(func(r rune) rune {
				if r < 0x20 {
					return -1
				}
				return r
			}, strings.TrimSpace(v))
		} else if v, ok := strings.CutPrefix(l, "packageName:"); ok {
			cur.Package = strings.TrimSpace(v)
		}
	}
	flush()
	return apps
}

// hidden: Android's own pieces, not apps to put on the TV.
func hidden(pkg string) bool {
	for _, p := range []string{"com.android.", "org.lineageos.", "com.google.android.", "android.ext."} {
		if strings.HasPrefix(pkg, p) {
			return true
		}
	}
	return pkg == "com.android" || pkg == "org.lineageos"
}

// Step is how the runner drives Android: each step is a command and
// whether it runs as the kiosk account (else as root).
type Step struct {
	Args  []string
	Kiosk bool
}

// StartSteps start Android on the TV: the container service, a seat for
// the kiosk account, then cage (a full-screen Wayland compositor) running
// Waydroid's full interface as that account.
func StartSteps() []Step {
	return []Step{
		{Args: []string{"systemctl", "start", "waydroid-container.service"}},
		{Args: []string{"seatd", "-g", "strata-kiosk"}},
		{Args: []string{"cage", "-d", "-s", "--", "waydroid", "show-full-ui"}, Kiosk: true},
	}
}

// LaunchArgs opens one app once the Android session runs.
func LaunchArgs(pkg string) []string { return []string{"waydroid", "app", "launch", pkg} }

// InstallArgs installs an APK in the running session.
func InstallArgs(apk string) []string { return []string{"waydroid", "app", "install", apk} }

// KeyArgs sends an Android key code (as root, into the container).
func KeyArgs(code string) []string { return []string{"waydroid", "shell", "input", "keyevent", code} }

// StopSteps stop Android: the session (as the kiosk account), then the
// container service, so nothing of Android stays in memory.
func StopSteps() []Step {
	return []Step{
		{Args: []string{"waydroid", "session", "stop"}, Kiosk: true},
		{Args: []string{"systemctl", "stop", "waydroid-container.service"}},
	}
}

// QueueDir holds the APKs to install at the next Android start.
func QueueDir() string { return filepath.Join(DataDir, "apk-queue") }

// AppsFile is the list of apps, saved while Android runs.
func AppsFile() string { return filepath.Join(DataDir, "apps.txt") }

// SavedApps reads the list saved by the last Android session.
func SavedApps() []App {
	b, err := os.ReadFile(AppsFile())
	if err != nil {
		return []App{}
	}
	apps := ParseApps(string(b))
	if apps == nil {
		return []App{}
	}
	return apps
}

// fdroidScript turns on F-Droid's automatic updates ("updateAutoDownload":
// updates are downloaded and installed by themselves) unless F-Droid's
// preferences already say something about it: run once, as root inside
// Android, when F-Droid is installed. Exit status 3: F-Droid is not there
// yet.
const fdroidScript = `d=/data/data/org.fdroid.fdroid
[ -d "$d" ] || exit 3
f=$d/shared_prefs/org.fdroid.fdroid_preferences.xml
am force-stop org.fdroid.fdroid
u=$(stat -c %u "$d")
mkdir -p "$d/shared_prefs"
if [ -f "$f" ]; then
  grep -q '"updateAutoDownload"' "$f" && exit 0
  sed -i 's#</map>#    <boolean name="updateAutoDownload" value="true" />\n</map>#' "$f"
else
  printf '%s\n' "<?xml version='1.0' encoding='utf-8' standalone='yes' ?>" '<map>' '    <boolean name="updateAutoDownload" value="true" />' '</map>' > "$f"
fi
chown "$u:$u" "$d/shared_prefs" "$f"
chmod 771 "$d/shared_prefs"
chmod 660 "$f"
restorecon -R "$d/shared_prefs" 2>/dev/null
exit 0`

// FDroidAutoUpdateArgs is the command (as root) that turns on F-Droid's
// automatic updates.
func FDroidAutoUpdateArgs() []string {
	return []string{"waydroid", "shell", "--", "sh", "-c", fdroidScript}
}

// FDroidMarker exists once F-Droid's automatic updates were turned on (the
// user may then change them in F-Droid: StrataOS does not again).
func FDroidMarker() string { return filepath.Join(DataDir, ".fdroid-autoupdate") }
