// Package api is the HTTP layer of StrataOS.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/certs"
	"strataos/internal/docker"
	"strataos/internal/guard"
	"strataos/internal/health"
	"strataos/internal/i18n"
	"strataos/internal/jobs"
	"strataos/internal/network"
	"strataos/internal/plainerr"
	"strataos/internal/sso"
	"strataos/internal/store"
	"strataos/internal/stt"
	"strataos/internal/sys"
	"strataos/internal/system"
	"strataos/internal/tvapps"
)

type Error struct {
	Status int
	Msg    string
	// Err, when set, is the error Msg comes from (a plain error keeps its
	// technical detail through it).
	Err error
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Err }

func badRequest(msg string) error { return &Error{Status: http.StatusBadRequest, Msg: msg} }

// badErr is badErr(err) keeping err (and its detail).
func badErr(err error) error {
	return &Error{Status: http.StatusBadRequest, Msg: err.Error(), Err: err}
}
func notFound(msg string) error { return &Error{Status: http.StatusNotFound, Msg: msg} }

type Server struct {
	// bg tracks notifications being sent (tests wait for them before their data folder goes).
	bg sync.WaitGroup
	// loopStop is closed to stop the background loops (dlLoop…) at shutdown and in tests.
	loopStop chan struct{}

	// Scans started a little after uploads (upload_index.go).
	cinemaSoon, photosSoon soon

	store    *store.Store
	jobs     *jobs.Manager
	monitor  *system.Monitor
	docker   *docker.Client
	sessions *sessions
	limiter  *limiter
	web      fs.FS
	version  string
	dataDir  string
	mux      *http.ServeMux
	certs    *certs.Manager
	// dnsMu serializes the DNS-01 certificate requests of the main domain.
	dnsMu sync.Mutex
	// httpPort is the plain HTTP port, given to media receivers in stream URLs.
	httpPort string
	// diskAlerts: failing or weakening disks found by the last health check.
	diskAlerts atomic.Pointer[[]alert]
	// alertMemory: the alerts already told (alert_memory.go).
	alertMemOnce sync.Once
	alertMemory  *alertMemory
	// hist: SMART, SSD cache and volume usage history (h_health.go).
	hist *health.Store
	// recorded: every route registered through the helpers, for the
	// OpenAPI document (openapi.go).
	recorded []apiRoute
	// mcp: the Model Context Protocol server (h_mcp.go), built once.
	mcpOnce sync.Once
	mcpHTTP http.Handler
	// assistantConf holds the armed confirmations of the conversational
	// assistant (h_assistant.go); zero value usable (arm lazy-inits the map).
	assistantConf mcpConfirmations
	// chatgptWaits holds the pending ChatGPT account sign-ins (h_assistant_chatgpt.go):
	// the PKCE verifier of every started sign-in, keyed by its state, until it
	// is pasted back or expires.
	chatgptMu      sync.Mutex
	chatgptWaits   map[string]chatgptWait
	chatgptDevices map[string]*chatgptDevice
	// mcpConf holds the write requests of MCP clients waiting for a
	// person's approval (h_mcp.go).
	mcpConf mcpConfirmations
	// sso: the OpenID provider of the apps (sso.go).
	sso *sso.Provider
	// tvcat: the catalog of TV apps in use (h_hdmi_apps.go), opened once.
	tvcatOnce sync.Once
	tvcat     *tvapps.Store
}

type Config struct {
	Store   *store.Store
	Web     fs.FS
	Version string
	DataDir string
	Certs   *certs.Manager
	// HTTPPort is the port of the plain HTTP listener ("" = 7070).
	HTTPPort string
}

func New(c Config) *Server {
	s := &Server{
		store: c.Store, jobs: jobs.NewManager(), monitor: system.NewMonitor(), docker: docker.New(),
		sessions: newSessions(filepath.Join(c.DataDir, "sessions.json")), limiter: &limiter{hits: map[string][]time.Time{}},
		web: c.Web, version: c.Version, dataDir: c.DataDir, mux: http.NewServeMux(), certs: c.Certs, httpPort: c.HTTPPort,
		loopStop: make(chan struct{}),
	}
	// The monitor samples while someone looks at it, or always when resource
	// alerts or routines on CPU or memory need its last minute.
	s.monitor.Keep = func() bool {
		keep := false
		s.store.Read(func(st *store.State) {
			keep = st.Settings.CpuAlertPct > 0 || st.Settings.MemAlertPct > 0
			for _, rt := range st.Routines {
				keep = keep || (rt.Enabled && (rt.Trigger == "cpu" || rt.Trigger == "mem"))
			}
		})
		return keep
	}
	if s.httpPort == "" {
		s.httpPort = "7070"
	}
	s.hist = health.NewStore(filepath.Join(c.DataDir, "health"))
	oidcClient.TLSFor = s.oidcTLS
	s.jobs.Policy = jobCancelPolicy
	s.jobs.OnFinish = func(j jobs.Snapshot) {
		level := "info"
		msg := j.Title + ": finished"
		if j.Status == jobs.Cancelled {
			level, msg = "warning", j.Title+": stopped by "+j.CancelledBy
			s.store.Log(level, "job", j.User, msg)
			return
		}
		if j.Status == jobs.Failed {
			level = "error"
			msg = j.Title + ": failed — " + j.Error
		}
		s.store.Log(level, "job", j.User, msg)
		if level == "error" {
			// Key and arguments: the title and the plain error are
			// translated each on their own, never as one mixed sentence.
			if name, ok := strings.CutPrefix(j.Title, "Backup: "); ok && j.Type == "backup" {
				s.notifyKey("error", "Backup failed", "The backup “{0}” failed: {1}", name, j.Error)
			} else {
				s.notifyKey("error", "Task failed", "{0}: failed — {1}", j.Title, j.Error)
			}
		}
	}
	network.OnRollback = func(reason string) {
		msg := "Network change rolled back (" + reason + "): the previous configuration is active again"
		s.store.Log("warning", "network", "", msg)
		s.notify("warning", "Network restored", msg)
		fwKick()
	}
	network.Recover()
	go network.StartAP()
	// 0.27: a NAS that already used an experimental feature keeps it.
	s.migrateExperimental()
	s.routes()
	reportServer.Store(s)
	s.watchLogAlerts()
	go s.applyProfile()
	go func() {
		// Speech-to-text models out of the daemon's 0700 folder (0.18.7).
		if err := stt.MigrateModels(); err != nil {
			s.store.Log("warning", "stt", "", err.Error())
		}
	}()
	go s.applyServiceDefaults()
	go s.syncMirror()
	go s.healthWatcher()
	go s.dockerHealthLoop()
	go s.schedulerLoop()
	go s.routinesLoop()
	go s.haLoop()
	go s.haContinuousLoop()
	go s.ransomLoop()
	go s.ransomFileServicesLoop()
	go s.trapLoop()
	go s.ddnsLoop()
	go s.vpnLoop()
	go s.vpnDockerEvents()
	go s.photoLoop()
	go s.musicLoop()
	go s.fulltextLoop()
	go s.spotlightLoop()
	go s.certLoop()
	go s.smartLoop()
	go s.smartResultsLoop()
	go s.migrateSmartTargets()
	go s.speechLoop()
	go s.shareQuotaLoop()
	go s.energyLoop()
	go s.tieringLoop()
	go s.warrantyLoop()
	go s.loansLoop()
	go s.upkeepLoop()
	go s.healthbookLoop()
	go s.parcelsLoop()
	go s.gardenLoop()
	go s.subsLoop()
	go s.versionLinksLoop()
	go s.lockedSharesNotice()
	go s.guardLoop()
	go s.parentalLoop()
	go s.iscsiLoop()
	go s.configAutoLoop()
	go s.hardwareLoop()
	go s.vmAutostartLoop()
	go s.lxcAutostartLoop()
	go s.nvrLoop()
	go s.fleetResume()
	go s.fleetHealthLoop()
	go s.watchedLoop()
	go s.xferJanitor()
	go s.autoUpdateLoop()
	go s.spaceLoop()
	go s.journalCapApply()
	go s.consoleLoop()
	go s.cecLoop()
	go s.tvDetectLoop()
	go s.tvProfilesLoop()
	go s.tvUpdatesLoop()
	go s.mobileUploadsLoop()
	go s.passLoop()
	go s.syncthingLoop()
	go s.papersLoop()
	go s.rpiKernelResume()
	go s.cephLoop()
	go s.vmcLoop()
	go s.dockerUpdatesLoop() // Android app v2 (part A): container updates
	go s.dockerStacksLoop()  // auto-update and auto-pull schedules of the stacks
	go s.replaceResume()
	go s.sysDiskResume()
	go s.agendaLoop()
	go s.fwLoop()
	go s.listsLoop()
	go s.emergencyLoop()
	go s.petsLoop()
	go s.updateSelfCheck(s.selfBase(), 20*time.Second)
	return s
}

// plainHTTPAllowed applies the administrator's HTTP access choice
// (Settings.WebHTTP) to a request that arrived without TLS. The default
// ("local") keeps the interface reachable over plain HTTP from the local
// network — the historical http://<nas>:7070 — and refuses it from the
// Internet; "any" is the explicit opt-in to HTTP from anywhere; "https"
// redirects the interface to the HTTPS port. A loopback TCP peer always
// passes, whatever the forwarding headers say: it is a tunnel or reverse
// proxy running on the NAS itself (cloudflared pointed at
// http://localhost:7070, a user's proxy), which carried the request over
// its own encrypted link, so the cleartext-on-the-Internet risk this gate
// targets does not exist on that hop. The forwarded client address is only
// used for peers that are not loopback. The machine endpoints the NAS's own containers call over
// host.docker.internal:7070 (office file/callback, SSO token/userinfo,
// metrics — all signed or token-authenticated) stay reachable from the
// local network in every mode: choosing HTTPS for the interface must not
// break the apps running on the NAS itself.
func (s *Server) plainHTTPAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	mode := ""
	s.store.Read(func(st *store.State) { mode = st.Settings.WebHTTP })
	if mode == "any" {
		return true
	}
	// Unless that proxy says the hop before it was plain HTTP itself
	// (X-Forwarded-Proto: http, a proxy published in cleartext): then the
	// forwarded client decides, as for any other peer.
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && peer.Addr().Unmap().IsLoopback() &&
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "http") {
		return true
	}
	ip, _ := netip.ParseAddr(clientIP(r))
	if ip.IsLoopback() {
		return true
	}
	if guard.Private(ip) && (mode != "https" || internalHTTPPath(r.URL.Path)) {
		return true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		http.Redirect(w, r, "https://"+net.JoinHostPort(host, "7443")+r.URL.RequestURI(), http.StatusFound)
	} else {
		http.Error(w, "plain HTTP is not allowed for this address: use HTTPS on port 7443", http.StatusForbidden)
	}
	return false
}

// internalHTTPPath: the endpoints containers on this NAS call over plain
// HTTP through host.docker.internal (see plainHTTPAllowed).
func internalHTTPPath(p string) bool {
	switch p {
	case "/api/office/file", "/api/office/callback",
		"/api/sso/token", "/api/sso/userinfo", "/api/sso/revoke", "/api/sso/jwks",
		"/.well-known/openid-configuration", "/metrics":
		return true
	}
	return false
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	applyHTTPDeadlines(w, r) // timeouts.go: bounded, except streaming/upload
	if !s.plainHTTPAllowed(w, r) {
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "same-origin")
	// StrataOS apps not installed or turned off (h_appstore.go).
	if s.appGate(w, r) {
		return
	}
	s.mux.ServeHTTP(w, r)
}

// h adapts a handler returning (value, error) into JSON responses.
type handler func(r *http.Request) (any, error)

func (s *Server) wrap(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		v, err := h(r)
		if err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		lang := ""
		if al := r.Header.Get("Accept-Language"); al != "" && !strings.HasPrefix(al, "en") {
			lang = s.reqLang(r)
		}
		body, err := json.Marshal(v)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		if lang != "" && lang != "en" {
			body = localize(body, lang)
		}
		writeJSONBody(w, r, http.StatusOK, append(body, '\n'))
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) { writeErrLang(w, err, "en") }

// writeErrLang writes err with its message in lang.
func writeErrLang(w http.ResponseWriter, err error, lang string) {
	status := http.StatusInternalServerError
	var e *Error
	var de *docker.APIError
	var ce *sys.CmdError
	switch {
	case errors.As(err, &e):
		status = e.Status
	case errors.As(err, &de):
		status = de.Status
		if status < 400 || status > 599 {
			status = 500
		}
	case errors.As(err, &ce):
		status = http.StatusUnprocessableEntity
	}
	if status >= 500 {
		slog.Error("request failed", "err", err)
	}
	msg := err.Error()
	body := map[string]string{}
	// A known failure (timeout, refused connection, full disk, busy
	// device…) is said in plain words; the raw text is kept as its detail.
	if pe := plainerr.Of(err); pe != nil {
		msg = pe.Msg
		body["code"] = pe.Code
		if pe.Detail != "" && pe.Detail != pe.Msg {
			body["detail"] = pe.Detail
		}
	}
	if lang != "" && lang != "en" {
		msg = i18n.T(lang, msg)
	}
	body["error"] = msg
	writeJSON(w, status, body)
}

// nonNil sends an empty list instead of null: the pages read the lists of an
// answer without checking (vm/e2e.d/12-api-contracts.sh checks them).
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && err != io.EOF {
		return badRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

func qInt(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// Route registration helpers. Each helper records the pattern for the
// OpenAPI document (openapi.go) before wiring the handler.
func (s *Server) public(pattern string, h handler) {
	s.record(pattern, "public")
	s.mux.Handle(pattern, s.wrap(h))
}

// publicForm is public for a form of the web interface (no session yet):
// requests another site makes a browser send are refused (sameOriginOnly).
func (s *Server) publicForm(pattern string, h handler) {
	s.record(pattern, "public")
	s.mux.Handle(pattern, sameOriginOnly(s.wrap(h).ServeHTTP))
}
func (s *Server) user(pattern string, h handler) {
	s.record(pattern, "user")
	s.mux.Handle(pattern, s.authenticate(s.wrap(h), false))
}
func (s *Server) admin(pattern string, h handler) {
	s.record(pattern, "admin")
	if needsDocker(pattern) {
		inner := h
		h = func(r *http.Request) (any, error) {
			// Nothing changes Docker while its data moves (docker_move.go).
			if dockerMoving.Load() {
				return nil, errDockerMoving
			}
			// Docker sleeps until something needs it (services_defaults.go).
			if s.dockerDormant() {
				if err := s.dockerWake(r.Context()); err != nil {
					slog.Warn("docker start", "err", err)
				}
			}
			return inner(r)
		}
	}
	s.mux.Handle(pattern, s.authenticate(s.wrap(h), true))
}

// needsDocker tells whether an administrator route changes containers,
// stacks or apps (any method but GET under the Docker and App Center APIs),
// or reads what a sleeping Docker cannot answer without starting.
func needsDocker(pattern string) bool {
	m, p, ok := strings.Cut(pattern, " ")
	if !ok || m == "GET" {
		return false
	}
	// Moving Docker's data: stops and starts Docker itself.
	if strings.HasPrefix(p, "/api/docker/data") {
		return false
	}
	return strings.HasPrefix(p, "/api/docker/") || strings.HasPrefix(p, "/api/apps/") || p == "/api/nvr/frigate/install"
}

// apiRoute is a recorded route for the OpenAPI document.
type apiRoute struct {
	Method string // HTTP method, or "" when the pattern accepts any
	Path   string
	Level  string // public | user | admin
}

// record parses a registration pattern ("GET /api/x" or "/api/x").
func (s *Server) record(pattern, level string) {
	method := ""
	if m, p, ok := strings.Cut(pattern, " "); ok {
		method, pattern = m, p
	}
	s.recorded = append(s.recorded, apiRoute{Method: method, Path: pattern, Level: level})
}
func (s *Server) adminRaw(pattern string, h http.HandlerFunc) {
	s.mux.Handle(pattern, s.authenticate(h, true))
}
func (s *Server) userRaw(pattern string, h http.HandlerFunc) {
	s.mux.Handle(pattern, s.authenticate(h, false))
}

// audit records an action performed by the current user.
func (s *Server) audit(r *http.Request, category, msg string) {
	s.store.Log("info", category, userOf(r), msg)
}

func (s *Server) routes() {
	s.authRoutes()
	s.systemRoutes()
	s.logAlertRoutes()
	s.wifiRoutes()
	s.storageRoutes()
	s.smartPlanRoutes()
	s.ejectRoutes()
	s.storagePlanRoutes()
	s.connectRoutes()
	s.portRoutes()
	s.monitorDeviceRoutes()
	s.updateCheckRoutes()
	s.userRoutes()
	s.passPolicyRoutes()
	s.inviteRoutes()
	s.desktopRoutes()
	s.uxRoutes()
	s.uiRoutes()
	s.appStoreRoutes()
	s.startRoutes()
	s.bridgeRoutes()
	s.firewallRoutes()
	s.vnetRoutes()
	s.vnetShareRoutes()
	s.wallpaperRoutes()
	s.loginBackgroundRoutes()
	s.shareRoutes()
	s.dockerRoutes()
	s.customAppRoutes()
	s.exposureRoutes()
	s.fileRoutes()
	s.fileVersionsRoutes()
	s.migrateRoutes()
	s.migrateNASRoutes()
	s.takeoutRoutes()
	s.recycleRoutes()
	s.fulltextRoutes()
	s.searchRoutes()
	s.editorRoutes()
	s.viewerRoutes()
	s.officeRoutes()
	s.scheduleRoutes()
	s.routineRoutes()
	s.backupRoutes()
	s.tlsRoutes()
	s.timeMachineRoutes()
	s.quotaRoutes()
	s.twoFactorRoutes()
	s.accessRoutes()
	s.tokenRoutes()
	s.passkeyRoutes()
	s.secondFactorRoutes()
	s.sessionRoutes()
	s.oidcRoutes()
	s.s3Routes()
	s.certRoutes()
	s.upsRoutes()
	s.vmRoutes()
	s.lxcRoutes()
	s.cloudRoutes()
	s.davRoutes()
	s.agendaRoutes()
	s.fileServiceRoutes()
	s.directoryRoutes()
	s.antivirusRoutes()
	s.haRoutes()
	s.ransomRoutes()
	s.vpnRoutes()
	s.photoRoutes()
	s.photoEditRoutes()
	s.restoreRoutes()
	s.distUpgradeRoutes()
	s.spaceRoutes()
	s.dataProtectRoutes()
	s.protectAssistantRoutes()
	s.computerRoutes()
	s.computerPlanRoutes()
	s.rescueRoutes()
	s.updateRoutes()
	s.mirrorRoutes()
	s.reportRoutes()
	s.healthRoutes()
	s.trendsRoutes()
	s.linkRoutes()
	s.albumRoutes()
	s.notesAppRoutes()
	s.listsRoutes()
	s.recipesRoutes()
	s.budgetRoutes()
	s.warrantyRoutes()
	s.journalRoutes()
	s.dashboardRoutes()
	s.papersRoutes()
	s.loansRoutes()
	s.schoolRoutes()
	s.upkeepRoutes()
	s.kittyRoutes()
	s.emergencyRoutes()
	s.petsRoutes()
	s.guestsRoutes()
	s.healthbookRoutes()
	s.parcelsRoutes()
	s.gardenRoutes()
	s.subscriptionsRoutes()
	s.chatRoutes()
	s.newsRoutes()
	s.libraryRoutes()
	s.musicRoutes()
	s.mealsRoutes()
	s.familyTreeRoutes()
	s.saasRoutes()
	s.fileLockRoutes()
	s.smartRoutes()
	s.energyRoutes()
	s.versionRoutes()
	s.snapshotRoutes()
	s.guardRoutes()
	s.parentalRoutes()
	s.vaultRoutes()
	s.datastoreRoutes()
	s.metricsRoutes()
	s.fleetRoutes()
	s.fleetHealthRoutes()
	s.fleetXferRoutes()
	s.remoteRoutes()
	s.remoteCheckRoutes()
	s.iscsiRoutes()
	s.configRoutes()
	s.storageToolsRoutes()
	s.replaceRoutes()
	s.sysDiskRoutes()
	s.uninstallRoutes()
	s.hardwareRoutes()
	s.gpuRoutes()
	s.clientErrorRoutes()
	s.notesRoutes()
	s.supportRoutes()
	s.mediaRoutes()
	s.mediaServerRoutes()
	s.syncthingRoutes()
	s.mailRoutes()
	s.dlRoutes()
	s.cinemaRoutes()
	s.nvrRoutes()
	s.consoleRoutes()
	s.hdmiRoutes()
	s.mobileRoutes()
	s.browserPushRoutes()
	s.badgeRoutes()
	s.sttRoutes()
	s.mobileUploadRoutes()
	s.syncRoutes()
	s.marketRoutes()
	s.syncE2ERoutes()
	s.rpiKernelRoutes()
	s.openapiRoutes()
	s.mcpRoutes()
	s.assistantRoutes()
	s.chatgptRoutes()
	s.assistantProviderRoutes()
	s.assistantCatalogRoutes()
	s.assistantPresetRoutes()
	s.assistantOAuthRoutes()
	s.assistantModelRoutes()
	// Android app v2 (part A): file manager additions, container updates.
	s.fileMoreRoutes()
	s.filePropsRoutes()
	s.dockerUpdateRoutes()
	s.dockerMoveRoutes()
	s.passRoutes()
	s.clusterRoutes()
	s.cephRoutes()
	s.vmClusterRoutes()
	s.ssoRoutes()
	s.mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, notFound("unknown endpoint"))
	}))
	s.mux.Handle("/", http.HandlerFunc(s.static))
}

// static serves the embedded single page application.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if s.web == nil {
		http.Error(w, "web UI not built", http.StatusNotFound)
		return
	}
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if p == "" {
		p = "index.html"
	}
	if f, err := s.web.Open(p); err == nil {
		st, _ := f.Stat()
		f.Close()
		if st != nil && !st.IsDir() {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			serveStatic(w, r, s.web, p)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	serveStatic(w, r, s.web, "index.html")
}
