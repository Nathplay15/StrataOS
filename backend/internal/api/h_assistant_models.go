package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/sys"
)

// Local models: the assistant can run on models served on the NAS itself by
// the Ollama app (App Center), whose API listens on 127.0.0.1:11434 by
// default. This file lists, downloads, imports and removes those models; the
// endpoint the assistant chats with is then http://127.0.0.1:11434/v1.

// ollamaURL is where the Ollama app API is expected (its default port; a
// variable so tests use a fake Ollama).
var ollamaURL = "http://127.0.0.1:11434"

var modelNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:\-]{0,99}$`)

// ollamaCall performs one call to the local Ollama API.
func ollamaCall(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, ollamaURL+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return http.DefaultClient.Do(req)
}

type localModel struct {
	Name          string `json:"name"`
	Size          int64  `json:"size"`
	Family        string `json:"family,omitempty"`
	ParameterSize string `json:"parameterSize,omitempty"`
	Quantization  string `json:"quantization,omitempty"`
	Modified      string `json:"modified,omitempty"`
	Digest        string `json:"digest,omitempty"`
	// The last update check of this model (POST /api/assistant/models/update).
	Checked string `json:"checked,omitempty"`
	Updated bool   `json:"updated,omitempty"`
}

// ollamaTags is the answer of GET /api/tags.
type ollamaTags struct {
	Models []struct {
		Name       string    `json:"name"`
		Size       int64     `json:"size"`
		Digest     string    `json:"digest"`
		ModifiedAt time.Time `json:"modified_at"`
		Details    struct {
			Family            string `json:"family"`
			ParameterSize     string `json:"parameter_size"`
			QuantizationLevel string `json:"quantization_level"`
		} `json:"details"`
	} `json:"models"`
}

func (s *Server) assistantModelRoutes() {
	s.admin("GET /api/assistant/models", func(r *http.Request) (any, error) {
		out := map[string]any{"reachable": false, "models": []localModel{}, "ram": memTotal(), "free": ollamaFree(),
			"app": ollamaStack() != "", "docker": sys.Has("docker"), "recommended": recommendedModels(memTotal()), "current": s.localModelInUse()}
		list, err := ollamaList(r.Context())
		if err != nil {
			return out, nil
		}
		checks := modelChecks.snapshot()
		for i := range list {
			if c, ok := checks[list[i].Name]; ok {
				list[i].Checked, list[i].Updated = c.when.Format(time.RFC3339), c.updated
			}
		}
		out["reachable"], out["models"] = true, list
		return out, nil
	})

	// Download a model from the Ollama library (several GB, streamed).
	s.admin("POST /api/assistant/models/pull", func(r *http.Request) (any, error) {
		var req struct{ Name string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Name = strings.TrimSpace(req.Name)
		if !modelNameRe.MatchString(req.Name) {
			return nil, badRequest("invalid model name (e.g. mistral:7b)")
		}
		if err := checkModelSpace(req.Name, ollamaFree()); err != nil {
			return nil, err
		}
		s.audit(r, "assistant", "Downloading model "+req.Name)
		return s.jobs.Start("assistant", "Downloading model "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if err := ollamaPull(ctx, j, req.Name, ollamaFree()); err != nil {
				return err
			}
			j.Logf("Model %s ready", req.Name)
			return nil
		}), nil
	})

	// Update a model: download it again; Ollama only fetches what changed.
	// The job says whether it was already up to date.
	s.admin("POST /api/assistant/models/update", func(r *http.Request) (any, error) {
		var req struct{ Name string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Name = strings.TrimSpace(req.Name)
		if !modelNameRe.MatchString(req.Name) {
			return nil, badRequest("invalid model name")
		}
		before, err := ollamaDigest(r.Context(), req.Name)
		if err != nil {
			return nil, badRequest("Ollama is unreachable")
		}
		if before == "" {
			return nil, notFound("this model is not installed")
		}
		s.audit(r, "assistant", "Updating model "+req.Name)
		return s.jobs.Start("assistant", "Updating model "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if err := ollamaPull(ctx, j, req.Name, ollamaFree()); err != nil {
				return err
			}
			after, _ := ollamaDigest(ctx, req.Name)
			updated := after != "" && after != before
			modelChecks.set(req.Name, updated)
			if updated {
				j.Logf("Model %s updated", req.Name)
			} else {
				j.Logf("Model %s is already up to date", req.Name)
			}
			return nil
		}), nil
	})

	// Import a GGUF file from a shared folder into Ollama.
	s.admin("POST /api/assistant/models/import", func(r *http.Request) (any, error) {
		var req struct{ Path, Name string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Path, req.Name = filepath.Clean(req.Path), strings.TrimSpace(req.Name)
		if !strings.HasPrefix(req.Path, "/srv/strata/") || !strings.HasSuffix(strings.ToLower(req.Path), ".gguf") {
			return nil, badRequest("choose a .gguf file inside a volume")
		}
		if _, err := os.Stat(req.Path); err != nil {
			return nil, badRequest("file not found")
		}
		if req.Name == "" {
			req.Name = strings.TrimSuffix(filepath.Base(req.Path), filepath.Ext(req.Path))
		}
		if !modelNameRe.MatchString(req.Name) {
			return nil, badRequest("invalid model name")
		}
		s.audit(r, "assistant", "Importing model "+req.Name+" from "+req.Path)
		return s.jobs.Start("assistant", "Importing model "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			f, err := os.Open(req.Path)
			if err != nil {
				return err
			}
			defer f.Close()
			j.SetProgress(1)
			j.Logf("Hashing %s", req.Path)
			h := sha256.New()
			size, err := io.Copy(h, f)
			if err != nil {
				return err
			}
			digest := "sha256:" + hex.EncodeToString(h.Sum(nil))
			head, err := ollamaCall(ctx, http.MethodHead, "/api/blobs/"+digest, nil, "")
			if err != nil {
				return fmt.Errorf("Ollama is unreachable (install the Ollama app)")
			}
			head.Body.Close()
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			j.Logf("Uploading to Ollama")
			j.SetProgress(5)
			upload, err := ollamaCall(ctx, http.MethodPost, "/api/blobs/"+digest, f, "application/octet-stream")
			if err != nil {
				return fmt.Errorf("Ollama is unreachable")
			}
			io.Copy(io.Discard, upload.Body)
			upload.Body.Close()
			if upload.StatusCode/100 != 2 {
				return fmt.Errorf("Ollama refused the file (%d)", upload.StatusCode)
			}
			j.SetProgress(80)
			create, _ := json.Marshal(map[string]any{"model": req.Name, "files": map[string]string{"model.gguf": digest}, "stream": false})
			resp, err := ollamaCall(ctx, http.MethodPost, "/api/create", bytes.NewReader(create), "application/json")
			if err != nil {
				return fmt.Errorf("Ollama is unreachable")
			}
			defer resp.Body.Close()
			var out struct {
				Error string `json:"error"`
			}
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
			_ = json.Unmarshal(msg, &out)
			if out.Error != "" {
				return fmt.Errorf("%s", out.Error)
			}
			if resp.StatusCode/100 != 2 {
				return fmt.Errorf("Ollama answered %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
			}
			j.SetProgress(100)
			j.Logf("Model %s ready (%d MB)", req.Name, size>>20)
			return nil
		}), nil
	})

	// Remove a model from Ollama. The assistant using it switches to another
	// local model, or to none.
	s.admin("POST /api/assistant/models/delete", func(r *http.Request) (any, error) {
		var req struct{ Name string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Name = strings.TrimSpace(req.Name)
		if !modelNameRe.MatchString(req.Name) {
			return nil, badRequest("invalid model name")
		}
		list, err := ollamaList(r.Context())
		if err != nil {
			return nil, badRequest("Ollama is unreachable")
		}
		var freed int64
		var others []string
		for _, m := range list {
			if sameModel(m.Name, req.Name) {
				freed = m.Size
			} else {
				others = append(others, m.Name)
			}
		}
		body, _ := json.Marshal(map[string]string{"model": req.Name})
		dctx, dcancel := context.WithTimeout(r.Context(), 30*time.Second)
		resp, err := ollamaCall(dctx, http.MethodDelete, "/api/delete", bytes.NewReader(body), "application/json")
		if err != nil {
			dcancel()
			return nil, badRequest("Ollama is unreachable")
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		dcancel()
		if resp.StatusCode/100 != 2 {
			return nil, badRequest(fmt.Sprintf("Ollama answered %d", resp.StatusCode))
		}
		modelChecks.drop(req.Name)
		switched, err := s.switchLocalModel(req.Name, others)
		if err != nil {
			return nil, err
		}
		s.audit(r, "assistant", "Deleted model "+req.Name)
		return map[string]any{"freed": freed, "switched": switched}, nil
	})
}

// pullComplete checks the last status of an Ollama pull stream.
func pullComplete(last string) error {
	if last != "success" {
		return fmt.Errorf("the download ended before it was complete (last status: %q): try again", last)
	}
	return nil
}
