package db

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/meowpan/server/internal/domain"
)

// Project only explicit response columns. Normalize integer flags and byte counters across both drivers.
func Project(ctx context.Context, q Reader, query string, args ...any) ([]map[string]any, error) {
	rows, e := q.Query(ctx, query, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	list := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return nil, e
		}
		item := map[string]any{}
		for i, k := range cols {
			v := vals[i]
			if n, ok := v.(int64); ok {
				switch {
				case strings.HasSuffix(k, "_bytes"):
					v = strconv.FormatInt(n, 10)
				case k == "enabled" || k == "read_only" || k == "auto_renew":
					v = n != 0
				}
			}
			if k == "benefits_json" {
				k = "benefits"
				v = json.RawMessage(v.(string))
			}
			item[k] = v
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func Expiry(raw string) (any, error) {
	if raw == "" {
		return nil, nil
	}
	t, e := time.Parse(time.RFC3339Nano, raw)
	if e != nil || !t.After(time.Now()) {
		return nil, domain.NewAPIError(400, domain.CodeInvalidArgument, "失效时间须晚于当前时间", false)
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
}

func Changed(n interface{ RowsAffected() (int64, error) }, err error) error {
	if err != nil {
		return err
	}
	v, e := n.RowsAffected()
	if e != nil {
		return e
	}
	if v != 1 {
		return domain.NewAPIError(409, domain.CodeVersionConflict, "记录不存在或状态已变更", false)
	}
	return nil
}
