package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/meowpan/server/internal/db"
	"github.com/meowpan/server/internal/domain"
	"github.com/meowpan/server/internal/httpwrap"
)

func (s *Service) getSettings(r *http.Request) (any, error) {
	return db.Settings(r.Context(), s.db, s.cfg)
}

func setDefaultPolicy(ctx context.Context, tx *db.Tx, id string) error {
	var enabled bool
	err := tx.QueryRow(ctx, "SELECT enabled FROM storage_policies WHERE id=?", id).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("default_policy_id", "存储策略不存在")
	}
	if err != nil {
		return err
	}
	if !enabled {
		return invalid("default_policy_id", "请先启用该策略")
	}
	now := domain.NowUTC()
	// Built-in groups track the global default unless explicitly pointed elsewhere.
	if _, err := tx.Exec(ctx, `UPDATE groups SET default_policy_id=? WHERE id IN ('grp-user','grp-admin','grp-pro','grp-ultra') AND
 default_policy_id IN (SELECT id FROM storage_policies WHERE is_default=1)`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE storage_policies SET is_default=0,updated_at=? WHERE is_default=1 AND id<>?`, now, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE storage_policies SET is_default=1,updated_at=? WHERE id=?`, now, id); err != nil {
		return err
	}
	return db.PutSetting(ctx, tx, "default_policy_id", id, domain.PrincipalFromContext(ctx).UserID, now)
}

func (s *Service) updateSettings(r *http.Request) (any, error) {
	var patch map[string]json.RawMessage
	if e := httpwrap.DecodeJSON(r, &patch); e != nil {
		return nil, e
	}
	if len(patch) == 0 {
		return nil, invalid("request", "请提供设置项")
	}
	ctx := r.Context()
	var st db.SiteSettings
	err := s.mutate(r, "settings.update", "settings", "site", func(tx *db.Tx) error {
		old, err := db.Settings(ctx, tx, s.cfg)
		if err != nil {
			return err
		}
		for k, v := range patch {
			if string(v) == "null" {
				return invalid(k, "请填写有效值")
			}
			var val any
			switch k {
			case "site_name", "site_subtitle", "site_announcement", "default_group_id", "default_policy_id":
				var text string
				if json.Unmarshal(v, &text) != nil {
					return invalid(k, "请填写文本")
				}
				text = strings.TrimSpace(text)
				if k == "site_name" && text == "" {
					return invalid(k, "站点名称不能为空")
				}
				if k == "default_policy_id" {
					if err := setDefaultPolicy(ctx, tx, text); err != nil {
						return err
					}
					continue
				}
				if k == "default_group_id" {
					var exists bool
					if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM groups WHERE id=?)", text).Scan(&exists); err != nil {
						return err
					}
					if !exists {
						return invalid(k, "用户组不存在")
					}
				}
				val = text
			case "aria2_rpc_secret":
				var text string
				if json.Unmarshal(v, &text) != nil {
					return invalid(k, "密钥格式无效")
				}
				if text == "" {
					continue
				}
				enc, e := s.cfg.Seal(text, "aria2")
				if e != nil {
					return e
				}
				if e = db.PutSetting(ctx, tx, "secret:aria2", enc, domain.PrincipalFromContext(ctx).UserID, domain.NowUTC()); e != nil {
					return e
				}
				k = "aria2_secret_configured"
				val = true
			case "aria2_rpc_url":
				var text string
				if json.Unmarshal(v, &text) != nil {
					return invalid(k, "地址格式无效")
				}
				u, e := url.Parse(text)
				if text != "" && (e != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https")) {
					return invalid(k, "请填写无凭据的 HTTP(S) 地址")
				}
				val = text
			case "offline_max_size_bytes", "max_upload_bytes", "default_chunk_bytes":
				n, err := bytesValue(v, k, 0)
				if err != nil || n == 0 {
					return invalid(k, "请输入正整数字节数")
				}
				if k == "default_chunk_bytes" && n > 1<<30 {
					return invalid(k, "分片上限为 1 GiB")
				}
				val = domain.FormatBytesString(n)
			case "billing_enabled", "download_enabled", "aria2_enabled", "registration_enabled", "public_share_enabled", "drive_enabled", "offline_enabled":
				var flag bool
				if json.Unmarshal(v, &flag) != nil {
					return invalid(k, "请选择开启或关闭")
				}
				val = flag
			case "trash_retention_days":
				var n int
				if json.Unmarshal(v, &n) != nil || n < 0 || n > 36500 {
					return invalid(k, "保留天数应为 0 至 36500")
				}
				if _, err := tx.Exec(ctx, `UPDATE groups SET trash_retention_days=? WHERE id IN ('grp-admin','grp-user') AND trash_retention_days=?`, n, old.TrashRetentionDays); err != nil {
					return err
				}
				val = n
			default:
				return invalid("request", "未知的系统设置项")
			}
			if err := db.PutSetting(ctx, tx, k, val, domain.PrincipalFromContext(ctx).UserID, domain.NowUTC()); err != nil {
				return err
			}
		}
		st, err = db.Settings(ctx, tx, s.cfg)
		if err == nil && st.Aria2Enabled && st.Aria2URL == "" {
			return invalid("aria2_rpc_url", "请设置 Aria2 RPC 地址")
		}
		return err
	})
	return st, err
}

func (s *Service) listProviders(r *http.Request) (any, error) {
	return db.Providers(r.Context(), s.db, s.cfg, true, "")
}
func (s *Service) updateProvider(r *http.Request) (any, error) {
	var req struct {
		Enabled     *bool   `json:"enabled"`
		DisplayName *string `json:"display_name"`
		Description *string `json:"description"`
	}
	if e := httpwrap.DecodeJSON(r, &req); e != nil {
		return nil, e
	}
	if req.Enabled == nil && req.DisplayName == nil && req.Description == nil {
		return nil, invalid("request", "请提供接入设置")
	}
	ctx, key := r.Context(), r.PathValue("provider_key")
	var result db.Provider
	err := s.mutate(r, "provider.update", "oauth_provider", key, func(tx *db.Tx) error {
		list, err := db.Providers(ctx, tx, s.cfg, true, "")
		if err != nil {
			return err
		}
		for _, p := range list {
			if p.ProviderKey != key {
				continue
			}
			apply(&p.Enabled, req.Enabled)
			apply(&p.DisplayName, req.DisplayName)
			apply(&p.Description, req.Description)
			p.DisplayName = strings.TrimSpace(p.DisplayName)
			if p.DisplayName == "" {
				return invalid("display_name", "显示名不能为空")
			}
			if err := db.PutSetting(ctx, tx, "provider:"+key, p.ProviderConfig, domain.PrincipalFromContext(ctx).UserID, domain.NowUTC()); err != nil {
				return err
			}
			p.Available, err = db.ProviderAvailable(ctx, tx, s.cfg, key, "")
			result = p
			return err
		}
		return sql.ErrNoRows
	})
	return result, err
}
