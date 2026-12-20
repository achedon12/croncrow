package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Config keys of the Mattermost channel (besides url and template).
const (
	KeyChannel  = "channel"  // channel to post to instead of the webhook's own
	KeyUsername = "username" // name the posts show instead of the webhook's
)

// TextContentType is the content type a message template of Teams and
// Mattermost renders: plain text (Markdown for Mattermost).
const TextContentType = "text/plain"

var (
	mattermostChannel = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$|^@[a-z0-9][a-z0-9._-]{0,63}$`)
	// The Office 365 connectors of Teams are retired: their webhooks no
	// longer deliver.
	office365Host = regexp.MustCompile(`(?i)(^|\.)webhook\.office\.com$|(^|\.)outlook\.office(365)?\.com$`)
)

// validateChat checks a Teams or Mattermost channel (its url is checked
// by Validate).
func validateChat(c *store.Channel, u *url.URL) error {
	if c.Type == TypeTeams {
		if office365Host.MatchString(u.Hostname()) {
			return errors.New("url is an Office 365 connector webhook: those are retired, create a Workflows webhook in Teams instead")
		}
		if u.Scheme != "https" {
			return errors.New("url must be an https URL (a Teams Workflows webhook)")
		}
	}
	if c.Type == TypeMattermost {
		if ch := c.Config[KeyChannel]; ch != "" && !mattermostChannel.MatchString(ch) {
			return errors.New("channel must be a Mattermost channel name (lowercase, like town-square) or @username")
		}
		if name := c.Config[KeyUsername]; utf8.RuneCountInString(name) > 64 || strings.ContainsAny(name, "\r\n") {
			return errors.New("username must be at most 64 characters, on one line")
		}
	}
	if src := c.Config[KeyTemplate]; src != "" {
		for _, ev := range append([]string{"test"}, c.Events...) {
			if _, err := RenderTemplate(src, TextContentType, SampleMessage(ev)); err != nil {
				return fmt.Errorf("%w (with a sample %s message)", err, ev)
			}
		}
	}
	return nil
}

// chatText is the message text: the channel's template rendered, or the
// default text (with the digest written in Markdown).
func chatText(cfg map[string]string, m Message) (string, error) {
	if src := cfg[KeyTemplate]; src != "" {
		b, err := RenderTemplate(src, TextContentType, m)
		return string(b), err
	}
	text := m.Text
	if m.Digest != nil {
		text = DigestText(m.Digest, markdownText)
	}
	if m.URL != "" {
		text += "\n" + m.URL
	}
	return text, nil
}

// ChatBody renders the JSON body sent to a Teams Workflows webhook (an
// Adaptive Card) or a Mattermost incoming webhook.
func ChatBody(typ string, cfg map[string]string, m Message) ([]byte, error) {
	text, err := chatText(cfg, m)
	if err != nil {
		return nil, err
	}
	custom := cfg[KeyTemplate] != ""
	switch typ {
	case TypeTeams:
		var body []map[string]any
		if !custom {
			color := map[string]string{store.AlertFailure: "Attention", store.AlertOffline: "Attention", store.AlertMissed: "Warning",
				store.AlertDuration: "Warning", store.AlertDurationAnomaly: "Warning", store.AlertSLO: "Warning", store.AlertFreeze: "Warning", store.AlertChain: "Attention", store.AlertRecovered: "Good"}[m.Type]
			title := map[string]any{"type": "TextBlock", "text": emoji(m.Type) + " " + m.Title, "weight": "Bolder", "size": "Medium", "wrap": true}
			if color != "" {
				title["color"] = color
			}
			body = append(body, title)
		}
		// A TextBlock needs a blank line to break a line.
		body = append(body, map[string]any{"type": "TextBlock", "text": strings.ReplaceAll(text, "\n", "\n\n"), "wrap": true})
		actions := []map[string]any{}
		for _, a := range []struct{ title, url string }{{"Open in Croncrow", m.URL}, {"Incident", m.IncidentURL}, {"Acknowledge", m.AckURL}, {"Runbook", m.RunbookURL}} {
			if a.url != "" {
				actions = append(actions, map[string]any{"type": "Action.OpenUrl", "title": a.title, "url": a.url})
			}
		}
		card := map[string]any{
			"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
			"type":    "AdaptiveCard", "version": "1.4", "body": body,
		}
		// The snooze links fold under one button: Teams shows few actions.
		if len(m.SnoozeURLs) > 0 {
			var snooze []map[string]any
			for _, k := range []string{"1h", "4h", "24h"} {
				if u := m.SnoozeURLs[k]; u != "" {
					snooze = append(snooze, map[string]any{"type": "Action.OpenUrl", "title": "Snooze " + strings.TrimSuffix(k, "h") + " h", "url": u})
				}
			}
			actions = append(actions, map[string]any{"type": "Action.ShowCard", "title": "Snooze",
				"card": map[string]any{"type": "AdaptiveCard", "body": []map[string]any{}, "actions": snooze}})
		}
		if len(actions) > 0 {
			card["actions"] = actions
		}
		return json.Marshal(map[string]any{
			"type": "message",
			"attachments": []map[string]any{{
				"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card,
			}},
		})
	case TypeMattermost:
		if !custom {
			text = emoji(m.Type) + " **" + m.Title + "**\n" + text
		}
		msg := map[string]string{"text": text}
		if v := cfg[KeyChannel]; v != "" {
			msg["channel"] = v
		}
		if v := cfg[KeyUsername]; v != "" {
			msg["username"] = v
		}
		return json.Marshal(msg)
	}
	return nil, fmt.Errorf("not a chat service: %q", typ)
}

// sendChat posts a message to Teams or Mattermost. The webhook URL is a
// secret: it is never logged beyond its scheme and host.
func (s *Sender) sendChat(ctx context.Context, c *store.Channel, m Message) error {
	body, err := ChatBody(c.Type, c.Config, m)
	if err != nil {
		return &DeliveryError{Public: "delivery failed (message template: " + err.Error() + ")", Detail: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config["url"], bytes.NewReader(body))
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid URL)", Detail: innerError(err)}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Croncrow")
	return s.do(req, c.Type)
}
