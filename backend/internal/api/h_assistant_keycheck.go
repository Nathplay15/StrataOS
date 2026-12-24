package api

// API-key setup made easy (0.21). None of Mistral, DeepSeek, Kimi and
// Anthropic documents a sign-in that an app installed on someone's own NAS
// can use to call its models with that person's account (December 2026; the
// sources are in the 0.21 notes): the API key stays the way in. So the key
// check is made forgiving and its refusals are said in plain words:
//   - the pasted key is cleaned (spaces, quotes, a copied "Bearer " prefix);
//   - the provider's answer (401, 402, 403, 429, 5xx) becomes one sentence
//     that says what to do, the raw answer staying as the technical detail.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"strataos/internal/plainerr"
)

// providerHTTPError is the status and the provider's own words of a refused
// request (kept under the api *Error by getJSON).
type providerHTTPError struct {
	Status int
	Msg    string
}

func (e *providerHTTPError) Error() string {
	if e.Msg == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg)
}

// cleanAPIKey removes what is often copied with a key: surrounding spaces
// and quotes, a "Bearer " prefix, an "API_KEY=" assignment, line breaks.
func cleanAPIKey(k string) string {
	k = strings.TrimSpace(k)
	if i := strings.IndexByte(k, '='); i > 0 && i < 40 && !strings.ContainsAny(k[:i], " \t\"'") && strings.ToUpper(k[:i]) == k[:i] {
		k = strings.TrimSpace(k[i+1:]) // MISTRAL_API_KEY=… copied from a shell line
	}
	k = strings.Trim(k, "\"'` \t\r\n")
	if len(k) > 7 && strings.EqualFold(k[:7], "bearer ") {
		k = strings.TrimSpace(k[7:])
	}
	return strings.NewReplacer("\r", "", "\n", "", "\u200b", "", "\ufeff", "").Replace(k)
}

// apiKeyProblem returns a plain reason why a cleaned key cannot be right
// before it is even sent, or "".
func apiKeyProblem(k string) string {
	switch {
	case k == "":
		return "paste the API key of the provider first"
	case len(k) > 512:
		return "invalid characters"
	case strings.ContainsAny(k, " \t"):
		return "The key contains spaces: copy it again from the provider's page, in one piece."
	case len(k) < 16:
		return "The key is too short: copy it again from the provider's page, in one piece."
	}
	return ""
}

// noCreditWords: words of a refusal for lack of credit that some providers
// send with 429 (Kimi "exceeded_current_quota_error", OpenAI "insufficient_quota").
var noCreditWords = []string{"balance", "quota", "credit", "insufficient", "billing", "payment"}

// keyCheckError turns a refused key check into one plain sentence for the
// administrator, the provider's answer kept as the detail. Other errors
// (network, timeout) are returned as they are.
func keyCheckError(p *assistantPreset, key string, err error) error {
	var pe *providerHTTPError
	if !errors.As(err, &pe) {
		return err
	}
	low := strings.ToLower(pe.Msg)
	hasAny := func(words []string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	var code, msg string
	switch {
	case pe.Status == http.StatusUnauthorized && p.ID != "anthropic" && strings.HasPrefix(key, "sk-ant-"):
		code, msg = "auth", fmt.Sprintf("This looks like a key of Anthropic Claude, not of %s: choose Anthropic Claude in the list, or paste a key of %s.", p.Name, p.Name)
	case pe.Status == http.StatusUnauthorized:
		code, msg = "auth", fmt.Sprintf("%s refused the key: check that it was copied whole, and that it was not deleted or did not expire. Otherwise create a new key on its page.", p.Name)
	case pe.Status == http.StatusPaymentRequired, pe.Status == http.StatusTooManyRequests && hasAny(noCreditWords):
		code, msg = "no-credit", fmt.Sprintf("The key is right, but the %s account has no credit left or reached its spending limit: add credit on the provider's site, then test again.", p.Name)
	case pe.Status == http.StatusForbidden:
		code, msg = "forbidden", fmt.Sprintf("%s knows the key but does not allow it here: check its permissions or workspace in the provider's console, or create a new key.", p.Name)
	case pe.Status == http.StatusTooManyRequests:
		code, msg = "busy", fmt.Sprintf("%s receives too many requests right now: wait a minute, then test again.", p.Name)
	case pe.Status >= 500:
		code, msg = "provider-down", fmt.Sprintf("%s is not available right now: try again in a few minutes.", p.Name)
	default:
		return err
	}
	return &Error{Status: http.StatusBadRequest, Msg: msg, Err: plainerr.New(code, msg, err.Error())}
}
