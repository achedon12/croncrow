package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
)

// publicDeliveryError is what API clients see of a failed delivery: the
// generic message of a DeliveryError, or the missing SMTP configuration.
// Anything else is logged and reported as a plain failure.
func (s *Server) publicDeliveryError(channel string, err error) string {
	var de *notify.DeliveryError
	switch {
	case errors.As(err, &de):
		return de.Public
	case errors.Is(err, notify.ErrSMTPNotConfigured):
		return err.Error()
	}
	s.Log.Warn("notification failed", "channel", channel, "err", err)
	return "delivery failed"
}

// previewTemplate renders a webhook body template with sample data of one
// event, for the channel form. Errors are a 400 with the template error.
func (s *Server) previewTemplate(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Template    string `json:"template"`
		ContentType string `json:"content_type"`
		Event       string `json:"event"`
	}
	if !readJSON(w, r, 2*notify.MaxTemplateSize, &b) {
		return
	}
	if b.Event == "" {
		b.Event = "failure"
	}
	known := b.Event == "test"
	for _, e := range notify.Events() {
		known = known || e == b.Event
	}
	if !known {
		writeError(w, http.StatusBadRequest, "unknown event")
		return
	}
	ct := strings.TrimSpace(b.ContentType)
	if ct == "" {
		ct = notify.DefaultContentType
	}
	if strings.TrimSpace(b.Template) == "" {
		writeError(w, http.StatusBadRequest, "template is empty")
		return
	}
	body, err := notify.RenderTemplate(b.Template, ct, notify.SampleMessage(b.Event))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"body": string(body), "content_type": ct})
}

// sendDigest sends the digest of the past 7 days now, to every enabled
// channel subscribed to it, and says how each delivery went. It does not
// count as the week's digest.
func (s *Server) sendDigest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	channels, err := s.Monitor.DigestChannels(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type failure struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	out := struct {
		Sent   int       `json:"sent"`
		Failed []failure `json:"failed"`
	}{Failed: []failure{}}
	if len(channels) == 0 {
		writeJSON(w, http.StatusOK, out)
		return
	}
	now := time.Now().UTC()
	// The whole fleet's digest, and each team's for its own channels.
	digests := map[int64]notify.Message{}
	for i := range channels {
		c := &channels[i]
		var key int64
		if c.TeamID != nil {
			key = *c.TeamID
		}
		msg, ok := digests[key]
		if !ok {
			if msg, err = s.Monitor.Digest(ctx, now, c.TeamID); err != nil {
				s.internalError(w, r, err)
				return
			}
			digests[key] = msg
		}
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := s.Monitor.Sender.Send(sctx, c, msg)
		cancel()
		_ = s.Store.ChannelDelivered(ctx, c.ID, err)
		if err != nil {
			out.Failed = append(out.Failed, failure{ID: c.ID, Name: c.Name, Error: s.publicDeliveryError(c.Name, err)})
			continue
		}
		out.Sent++
	}
	writeJSON(w, http.StatusOK, out)
}
