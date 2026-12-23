package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

type FCM struct {
	endpoint string
	tokens   oauth2.TokenSource
	http     *http.Client
}

func WithFCM(client *FCM) Option {
	return func(d *Dispatcher) { d.fcm = client }
}

// Both vendor APIs carry credentials. Never follow an untrusted redirect or
// inherit a zero timeout from the notification proxy pool.
func vendorHTTP(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	bounded := *client
	if bounded.Timeout <= 0 || bounded.Timeout > 15*time.Second {
		bounded.Timeout = 15 * time.Second
	}
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &bounded
}

func LoadFCM(path string, client *http.Client) (*FCM, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return nil, errors.New("FCM service account unavailable")
	}
	var account struct {
		Project string `json:"project_id"`
		Email   string `json:"client_email"`
		KeyID   string `json:"private_key_id"`
		Key     string `json:"private_key"`
	}
	if json.Unmarshal(raw, &account) != nil || account.Project == "" || account.Email == "" || account.KeyID == "" {
		return nil, errors.New("invalid FCM account")
	}
	if _, err := parsePrivateKey(account.Key); err != nil {
		return nil, errors.New("invalid FCM signing key")
	}
	// The service account file selects the project, never the OAuth host.
	const authURL = "https://oauth2.googleapis.com/token"
	config := jwt.Config{
		Email: account.Email, PrivateKey: []byte(account.Key), PrivateKeyID: account.KeyID,
		Scopes:   []string{"https://www.googleapis.com/auth/firebase.messaging"},
		TokenURL: authURL,
	}
	client = vendorHTTP(client)
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)
	return &FCM{
		endpoint: "https://fcm.googleapis.com/v1/projects/" + url.PathEscape(account.Project) + "/messages:send",
		tokens:   config.TokenSource(ctx), http: client,
	}, nil
}

// HTTP v1 addresses one token per call. Bound parallelism and reuse the
// access token for every recipient of a localized message.
func (f *FCM) send(ctx context.Context, data map[string]string, tokens []string) ([]string, error) {
	if f == nil || len(tokens) == 0 {
		return nil, nil
	}
	access, err := f.tokens.Token()
	if err != nil || !access.Valid() {
		return nil, errors.New("FCM authorization failed")
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var stale []string
	var firstErr error
	slots := make(chan struct{}, 8)
	for _, token := range compactTokens(tokens) {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			gone, err := f.sendOne(ctx, access, token, data)
			mu.Lock()
			defer mu.Unlock()
			if gone {
				stale = append(stale, token)
			}
			if firstErr == nil {
				firstErr = err
			}
		})
	}
	wg.Wait()
	return stale, errors.Join(firstErr, ctx.Err())
}

func (f *FCM) sendOne(ctx context.Context, access *oauth2.Token, token string, data map[string]string) (bool, error) {
	// Data-only keeps the OS from posting a second banner behind our back.
	payload, err := json.Marshal(map[string]any{"message": map[string]any{
		"token": token, "data": data, "android": map[string]string{"priority": "HIGH", "ttl": "86400s"},
	}})
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.endpoint, bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	access.SetAuthHeader(req)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.http.Do(req)
	if err != nil {
		return false, errors.New("FCM request failed")
	}
	defer res.Body.Close()
	var result struct {
		Name  string `json:"name"`
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result)
	if res.StatusCode == http.StatusOK && err == nil && result.Name != "" {
		return false, nil
	}
	if res.StatusCode == http.StatusNotFound && err == nil {
		for _, detail := range result.Error.Details {
			if detail.Code == "UNREGISTERED" {
				return true, nil
			}
		}
	}
	// A proxy or wrong project can also give a 404. Do not wipe every token
	// on a generic routing error or log the provider's untrusted response.
	return false, fmt.Errorf("FCM send: HTTP %d", res.StatusCode)
}
