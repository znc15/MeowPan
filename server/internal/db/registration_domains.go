package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

const RegistrationKey = "identity:registration"

type RegistrationPolicy struct {
	Allow    []string `json:"allow"`
	Deny     []string `json:"deny"`
	Host     string   `json:"smtp_host"`
	Port     int      `json:"smtp_port"`
	From     string   `json:"smtp_from"`
	Username string   `json:"smtp_username"`
}

type RegistrationConfig struct {
	RegistrationPolicy
	PasswordEnc string `json:"password_enc"`
}

func Registration(ctx context.Context, q Reader) (RegistrationConfig, error) {
	c := RegistrationConfig{RegistrationPolicy: RegistrationPolicy{Allow: []string{}, Deny: []string{}, Port: 587}}
	var raw string
	e := q.QueryRow(ctx, "SELECT value_json FROM system_settings WHERE key=?", RegistrationKey).Scan(&raw)
	if e == sql.ErrNoRows {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	return c, json.Unmarshal([]byte(raw), &c)
}

func (c RegistrationPolicy) Restricted() bool { return len(c.Allow)+len(c.Deny) > 0 }

var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func RegistrationDomain(raw string) string {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if len(d) > 253 || !strings.Contains(d, ".") {
		return ""
	}
	for _, label := range strings.Split(d, ".") {
		if !domainLabel.MatchString(label) {
			return ""
		}
	}
	return d
}

func (c RegistrationPolicy) Permits(email string, verified bool) bool {
	if !c.Restricted() {
		return true
	}
	local, host, ok := strings.Cut(email, "@")
	d := RegistrationDomain(host)
	return verified && ok && local != "" && d != "" && !slices.Contains(c.Deny, d) && (len(c.Allow) == 0 || slices.Contains(c.Allow, d))
}
