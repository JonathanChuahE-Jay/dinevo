// Package ai provides text generation behind a provider interface plus the
// grounded features built on it (descriptions, translation, menu Q&A,
// recommendations, group matching, sentiment).
//
// SAFETY CONTRACT (allergies): a language model is never the source of truth for
// whether a dish is safe. Allergen answers are computed deterministically from
// merchant-verified data (menu_items.allergen_status/allergens/cross_contact).
// Dishes with unknown status are reported as "unknown", never as safe. The model
// may only rephrase text that was already decided by this package.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Provider generates text. Implementations must be safe for concurrent use.
type Provider interface {
	Name() string
	Complete(ctx context.Context, system, user string) (string, error)
}

// ErrUnavailable means the provider could not be reached; callers fall back to Local.
var ErrUnavailable = errors.New("ai provider unavailable")

// Local is a deterministic, offline provider. It never invents facts: it
// templates text from the structured inputs it is given. Used by default and as
// the fallback when an external model is down.
type Local struct{}

func (Local) Name() string { return "local" }
func (Local) Complete(_ context.Context, _, user string) (string, error) {
	return strings.TrimSpace(user), nil
}

// HTTP talks to any OpenAI-compatible /chat/completions endpoint.
type HTTP struct {
	BaseURL string // e.g. https://api.openai.com/v1
	APIKey  string
	Model   string
	Client  *http.Client
}

func (h *HTTP) Name() string { return "http:" + h.Model }

func (h *HTTP) Complete(ctx context.Context, system, user string) (string, error) {
	if h.Client == nil {
		h.Client = &http.Client{Timeout: 20 * time.Second}
	}
	body, _ := json.Marshal(map[string]any{
		"model": h.Model, "temperature": 0.2,
		"messages": []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}},
	})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(h.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.APIKey)
	res, err := h.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("%w: status %d", ErrUnavailable, res.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("%w: bad response", ErrUnavailable)
	}
	return strings.TrimSpace(out.Choices[0].Message.Content), nil
}

// Chain tries providers in order; the last one should be Local.
type Chain []Provider

func (c Chain) Name() string {
	n := make([]string, len(c))
	for i, p := range c {
		n[i] = p.Name()
	}
	return strings.Join(n, ">")
}

// Complete returns the first success and which provider produced it.
func (c Chain) CompleteWith(ctx context.Context, system, user string) (string, string, error) {
	var last error
	for _, p := range c {
		out, err := p.Complete(ctx, system, user)
		if err == nil && strings.TrimSpace(out) != "" {
			return out, p.Name(), nil
		}
		last = err
	}
	if last == nil {
		last = ErrUnavailable
	}
	return "", "", last
}

func (c Chain) Complete(ctx context.Context, system, user string) (string, error) {
	out, _, err := c.CompleteWith(ctx, system, user)
	return out, err
}

// Fake is a scripted provider for tests.
type Fake struct {
	Reply string
	Err   error
	Calls []string
}

func (f *Fake) Name() string { return "fake" }
func (f *Fake) Complete(_ context.Context, system, user string) (string, error) {
	f.Calls = append(f.Calls, user)
	return f.Reply, f.Err
}
