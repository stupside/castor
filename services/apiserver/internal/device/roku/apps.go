package roku

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// checkChannel accepts a dev slot castor's own channel occupies, or that castor may install it in.
func (s *session) checkChannel(ctx context.Context) error {
	apps, err := s.queryApps(ctx)
	if err != nil {
		return fmt.Errorf("querying roku apps: %w", err)
	}
	if s.password != "" {
		return nil
	}
	if i := slices.IndexFunc(apps, func(a app) bool { return a.ID == devAppID }); i >= 0 {
		if strings.TrimSpace(apps[i].Title) == channelTitle {
			return nil
		}
		return errors.New("a different sideloaded channel occupies the Roku dev slot; set servers.api.devices.roku.password so Castor can replace it")
	}
	return errors.New("roku channel not installed and no developer password set: enable Developer Mode on the Roku, set a web-server password, and put it in servers.api.devices.roku.password")
}

// Prepare installs castor's channel on every connect when it may, so a stale one never plays.
func (s *session) Prepare(ctx context.Context) error {
	if s.appID != devAppID || s.password == "" {
		return nil
	}
	slog.InfoContext(ctx, "sideloading roku channel", "host", s.ecp.Hostname())
	return s.sideloadChannel(ctx, s.password)
}

type app struct {
	ID    string `xml:"id,attr"`
	Title string `xml:",chardata"`
}

func (s *session) queryApps(ctx context.Context) ([]app, error) {
	body, err := get(ctx, s.hc, s.ecp.JoinPath("query", "apps"), 1<<20)
	if err != nil {
		return nil, err
	}
	var list struct {
		XMLName xml.Name `xml:"apps"`
		Apps    []app    `xml:"app"`
	}
	if err := xml.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("decoding roku apps: %w", err)
	}
	return list.Apps, nil
}
