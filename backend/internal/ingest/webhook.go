package ingest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DecodeWebhookSecret decodes the 32-byte key issued by BambinoStatus.
func DecodeWebhookSecret(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	raw, ok := strings.CutPrefix(value, "whsec_")
	key, err := base64.StdEncoding.DecodeString(raw)
	if !ok || err != nil || len(key) != sha256.Size {
		return nil, errors.New("invalid webhook secret")
	}
	return key, nil
}

// Standard Webhooks signs the original bytes, including whitespace and Unicode.
// The sender may supply more than one signature during a key rotation.
func (m *Module) validWebhook(h http.Header, body []byte) bool {
	id, stamp := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || id == "" || len(id) > 128 || len(h.Values("Webhook-Id")) != 1 || len(h.Values("Webhook-Timestamp")) != 1 {
		return false
	}
	if delta := m.now().Sub(time.Unix(seconds, 0)); delta < -m.tolerance || delta > m.tolerance {
		return false
	}
	mac := hmac.New(sha256.New, m.webhook)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, header := range h.Values("Webhook-Signature") {
		for _, entry := range strings.Fields(header) {
			if encoded, ok := strings.CutPrefix(entry, "v1,"); ok {
				got, err := base64.StdEncoding.DecodeString(encoded)
				if err == nil && hmac.Equal(got, want) {
					return true
				}
			}
		}
	}
	return false
}

func (m *Module) serveWebhook(w http.ResponseWriter, r *http.Request, body []byte) {
	if !m.validWebhook(r.Header, body) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "")
		return
	}
	var envelope struct {
		Type string    `json:"type"`
		Data feedEvent `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "")
		return
	}
	switch envelope.Type {
	case "webhook.test":
		log.Print("kano-go: BambinoStatus webhook test verified")
		w.WriteHeader(http.StatusNoContent)
		return
	case "event.created":
	default:
		writeError(w, http.StatusBadRequest, "unsupported_type", "")
		return
	}
	data := envelope.Data
	if data.Seq <= 0 || r.Header.Get("Webhook-Id") != "evt_"+strconv.FormatInt(data.Seq, 10) {
		writeError(w, http.StatusBadRequest, "invalid_sequence", "")
		return
	}
	if data.Platform != "twitter" && data.Platform != "bilibili" && data.Platform != "youtube" {
		// A consumer can subscribe to platforms outside the board's scope.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	event, err := data.event(m.now())
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_event", err.Error())
		return
	}
	result, rejected := m.ingest(r.Context(), event)
	if rejected != nil {
		status := http.StatusUnprocessableEntity
		if rejected.Code == "storage_unavailable" {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, rejected.Code, rejected.Message)
		return
	}
	if result.Duplicate {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	m.process(r.Context(), []eventRequest{event})
	w.WriteHeader(http.StatusAccepted)
}
