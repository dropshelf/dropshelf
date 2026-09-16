package api

import (
	"net/http"

	"github.com/dropshelf/dropshelf/internal/config"
)

// InstanceRepr is what the dashboard needs to know about this instance before it renders a form.
// Nothing here is secret; the values are the public consequences of the configuration.
type InstanceRepr struct {
	Version      string             `json:"version"`
	AuthProvider string             `json:"authProvider"` // none or oidc
	BaseDomain   string             `json:"baseDomain"`
	Retention    RetentionRulesRepr `json:"retention"`
	Limits       LimitsRepr         `json:"limits"`
	Tokens       TokenRulesRepr     `json:"tokens"`
	Deploy       DeployRulesRepr    `json:"deploy"`
	Social       SocialRulesRepr    `json:"social"`
	Profiles     ProfileRulesRepr   `json:"profiles"`
}

// ProfileRulesRepr is what the dashboard needs before it renders a profile editor: the same two caps
// the routes enforce, read from the same configuration.
type ProfileRulesRepr struct {
	MaxAvatarBytes int64 `json:"maxAvatarBytes"`
	MaxBioBytes    int   `json:"maxBioBytes"`
}

// SocialRulesRepr is what the dashboard needs before it renders a comment box: the same byte cap
// addComment enforces, read from the same configuration.
type SocialRulesRepr struct {
	MaxCommentBytes int `json:"maxCommentBytes"`
}

type DeployRulesRepr struct {
	KeepHistory int `json:"keepHistory"` // versions kept per site besides the live one
}

type RetentionRulesRepr struct {
	Default     string   `json:"default"`   // e.g. 7d
	Presets     []string `json:"presets"`   // e.g. [1d 7d 30d 90d]
	MaxCustom   string   `json:"maxCustom"` // e.g. 365d
	AllowPinned bool     `json:"allowPinned"`
}

type LimitsRepr struct {
	MaxZipBytes     int64 `json:"maxZipBytes"`
	MaxFiles        int   `json:"maxFiles"`
	MaxFileBytes    int64 `json:"maxFileBytes"`
	MaxTotalBytes   int64 `json:"maxTotalBytes"`
	MaxSitesPerUser int   `json:"maxSitesPerUser"` // 0 means unlimited
}

type TokenRulesRepr struct {
	DefaultTTL string `json:"defaultTTL"` // e.g. 90d
	MaxTTL     string `json:"maxTTL"`     // e.g. 365d
}

// InstanceFromConfig builds the representation once at wiring time. Durations render in the
// configuration's own vocabulary, whole days as Nd and anything finer in Go's format (12h0m0s),
// which is what config.Duration reads back and so what the API accepts on a retention change or a
// token creation. One vocabulary, both directions.
func InstanceFromConfig(cfg *config.Config, version string) InstanceRepr {
	presets := make([]string, 0, len(cfg.Retention.Presets))
	for _, p := range cfg.Retention.Presets {
		presets = append(presets, p.String())
	}
	return InstanceRepr{
		Version:      version,
		AuthProvider: cfg.Auth.Provider,
		BaseDomain:   cfg.Server.BaseDomain,
		Retention: RetentionRulesRepr{Default: cfg.Retention.Default.String(), Presets: presets,
			MaxCustom: cfg.Retention.MaxCustom.String(), AllowPinned: cfg.Retention.AllowPinned},
		Limits: LimitsRepr{MaxZipBytes: int64(cfg.Deploy.MaxZipBytes), MaxFiles: cfg.Deploy.MaxFiles,
			MaxFileBytes: int64(cfg.Deploy.MaxFileBytes), MaxTotalBytes: int64(cfg.Deploy.MaxTotalBytes),
			MaxSitesPerUser: cfg.Limits.MaxSitesPerUser},
		Tokens:   TokenRulesRepr{DefaultTTL: cfg.Tokens.DefaultTTL.String(), MaxTTL: cfg.Tokens.MaxTTL.String()},
		Deploy:   DeployRulesRepr{KeepHistory: cfg.Deploy.KeepHistory},
		Social:   SocialRulesRepr{MaxCommentBytes: cfg.Social.MaxCommentBytes},
		Profiles: ProfileRulesRepr{MaxAvatarBytes: int64(cfg.Profiles.MaxAvatarBytes), MaxBioBytes: cfg.Profiles.MaxBioBytes},
	}
}

func (h *handlers) instance(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.Instance)
}
