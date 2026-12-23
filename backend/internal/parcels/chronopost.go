package parcels

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"strataos/internal/netguard"
)

// Result is what a carrier says about a number.
type Result struct {
	// Found: the carrier knows the number (no events yet: not handed over).
	Found  bool
	Events []Event
}

// RateLimitError: the carrier asks to wait (HTTP 429 or 503).
type RateLimitError struct{ After time.Duration }

func (e *RateLimitError) Error() string { return "the carrier asks to wait before the next check" }

// Fetcher fetches the events of a number from a carrier. lang is the
// language of the labels ("fr" or "en").
type Fetcher func(ctx context.Context, number, lang string) (Result, error)

// Fetchers are the carriers whose status the NAS fetches (Carrier.Auto).
// A variable for tests.
var Fetchers = map[string]Fetcher{
	"chronopost": fetchChronopost,
}

// Limits of an answer from a carrier (untrusted content).
const (
	maxAnswer    = 512 << 10
	fetchTimeout = 20 * time.Second
)

// HTTPClient reaches the carriers: public addresses only (netguard), https
// only, a short timeout. A variable for tests.
var HTTPClient = netguard.Client(netguard.Options{Timeout: fetchTimeout, HTTPSOnly: true, MaxRedirects: 2})

// ChronopostURL is the Chronopost tracking web service (public, no account:
// https://ws.chronopost.fr/tracking-cxf/TrackingServiceWS?wsdl). A variable
// for tests.
var ChronopostURL = "https://ws.chronopost.fr/tracking-cxf/TrackingServiceWS"

// UserAgent names the NAS to the carriers.
var UserAgent = "StrataOS-parcels/1"

// retryAfter reads a Retry-After header (seconds or a date); 0 when absent.
func retryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if n, err := strconv.Atoi(h); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

// post sends a request and returns at most maxAnswer bytes of the answer.
func post(ctx context.Context, url, contentType string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("SOAPAction", `""`)
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return nil, errors.New("the carrier cannot be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return nil, &RateLimitError{After: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, errors.New("the carrier cannot be reached")
	}
	if len(b) > maxAnswer {
		return nil, errors.New("the carrier's answer is too large")
	}
	// A SOAP fault comes with a 500: the body says why.
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusInternalServerError {
		return nil, fmt.Errorf("the carrier answered HTTP %d", resp.StatusCode)
	}
	return b, nil
}

func fetchChronopost(ctx context.Context, number, lang string) (Result, error) {
	l := "en_GB"
	if lang == "fr" {
		l = "fr_FR"
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:cxf="http://cxf.tracking.soap.chronopost.fr/"><soapenv:Body><cxf:trackSkybillV2><language>` +
		l + `</language><skybillNumber>` + html.EscapeString(number) + `</skybillNumber></cxf:trackSkybillV2></soapenv:Body></soapenv:Envelope>`
	b, err := post(ctx, ChronopostURL, "text/xml; charset=utf-8", []byte(body))
	if err != nil {
		return Result{}, err
	}
	return parseChronopost(b)
}

// chronopostAnswer is the part of the trackSkybillV2 answer the app reads.
type chronopostAnswer struct {
	Body struct {
		Fault *struct {
			String string `xml:"faultstring"`
		} `xml:"Fault"`
		Resp struct {
			Return struct {
				ErrorCode    int    `xml:"errorCode"`
				ErrorMessage string `xml:"errorMessage"`
				List         struct {
					Events []struct {
						Code   string `xml:"code"`
						Date   string `xml:"eventDate"`
						Label  string `xml:"eventLabel"`
						Office string `xml:"officeLabel"`
						Zip    string `xml:"zipCode"`
					} `xml:"events"`
				} `xml:"listEventInfoComp"`
			} `xml:"return"`
		} `xml:"trackSkybillV2Response"`
	} `xml:"Body"`
}

func parseChronopost(b []byte) (Result, error) {
	var a chronopostAnswer
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	if err := d.Decode(&a); err != nil {
		return Result{}, errors.New("the carrier's answer cannot be read")
	}
	if a.Body.Fault != nil {
		return Result{}, errors.New("the carrier refused the request")
	}
	r := a.Body.Resp.Return
	if r.ErrorCode != 0 {
		// 3: unknown number. Other codes: the service is in trouble.
		if r.ErrorCode == 3 {
			return Result{Found: false, Events: []Event{}}, nil
		}
		return Result{}, fmt.Errorf("the carrier answered error %d", r.ErrorCode)
	}
	out := Result{Events: []Event{}}
	for _, e := range r.List.Events {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(e.Date))
		if err != nil {
			continue
		}
		place := strings.TrimSpace(e.Office)
		if z := strings.TrimSpace(e.Zip); z != "" && place != "" {
			place += " (" + z + ")"
		}
		out.Events = append(out.Events, Event{Time: t, Label: strings.TrimSpace(e.Label), Place: place, Status: chronopostStatus(e.Code, e.Label)})
	}
	out.Events = cleanEvents(out.Events)
	out.Found = len(out.Events) > 0
	return out, nil
}

// chronopostStatus reads what an event means from its code, or else from
// its label (French or English).
func chronopostStatus(code, label string) Status {
	switch strings.TrimSpace(code) {
	case "D", "D1", "D2", "D3", "D4", "D5", "DD":
		return Delivered
	case "TA", "TD":
		return Out
	case "B", "BL", "R", "RL", "RD":
		return Pickup
	case "DC", "DP", "SC":
		return Announced
	}
	return statusFromLabel(label)
}

// statusFromLabel guesses a status from the words of an event (French or English).
func statusFromLabel(label string) Status {
	l := strings.ToLower(label)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(l, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("retour à l'expéditeur", "retourné", "return to sender", "returned to"):
		return Returned
	case has("livraison effectuée", "livré", "delivered"):
		return Delivered
	case has("en cours de livraison", "out for delivery", "with the courier", "avec le livreur"):
		return Out
	case has("disponible", "à retirer", "available for", "ready for collection", "pickup point", "point relais", "relais pickup"):
		return Pickup
	case has("avis de passage", "absent", "refusé", "avarie", "endommagé", "adresse", "incident", "damaged", "refused", "not delivered", "non livré"):
		return Problem
	case has("préparé par l'expéditeur", "en attente de prise en charge", "awaiting", "announced", "label created"):
		return Announced
	}
	return Transit
}
