package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

// The captive portal of a guest WiFi access point (strata-portal@.service,
// "strata portal"): listens on the hotspot address port 80 and redirects every
// request — including the captive-portal probes of phones and computers
// (/generate_204, /hotspot-detect.html, /ncsi.txt, …) — to the web interface
// of the NAS over HTTPS. It only ever binds the hotspot address (10.99.0.1),
// never a public interface.
func portalRun() {
	addr := "10.99.0.1:80"
	https := "https://10.99.0.1:7443/"
	// The address exists only once the access point is up: retry until then.
	var ln net.Listener
	var err error
	for i := 0; i < 60; i++ {
		ln, err = net.Listen("tcp", addr)
		if err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "portal: cannot listen on", addr, err)
		os.Exit(1)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", https)
		w.WriteHeader(http.StatusFound)
		fmt.Fprintf(w, "<html><body>Redirecting to the NAS: <a href=%q>%s</a></body></html>", https, https)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	log.Printf("portal: captive portal on %s, redirecting to %s", addr, https)
	if err := srv.Serve(ln); err != nil {
		fmt.Fprintln(os.Stderr, "portal:", err)
		os.Exit(1)
	}
}
