package storage

import (
	"strings"

	"github.com/meowpan/server/internal/config"
)

type s3PresetSpec struct {
	Driver           string
	Name             string
	DefaultRegion    string
	EndpointTemplate string
	ForcePathStyle   bool
}

var s3PresetSpecs = map[string]s3PresetSpec{
	"oss": {
		Driver:           "oss",
		Name:             "阿里云 OSS",
		DefaultRegion:    "cn-hangzhou",
		EndpointTemplate: "https://oss-{region}.aliyuncs.com",
		ForcePathStyle:   false,
	},
	"cos": {
		Driver:           "cos",
		Name:             "腾讯云 COS",
		DefaultRegion:    "ap-guangzhou",
		EndpointTemplate: "https://cos.{region}.myqcloud.com",
		ForcePathStyle:   false,
	},
	"obs": {
		Driver:           "obs",
		Name:             "华为云 OBS",
		DefaultRegion:    "cn-north-4",
		EndpointTemplate: "https://obs.{region}.myhuaweicloud.com",
		ForcePathStyle:   false,
	},
	"r2": {
		Driver:           "r2",
		Name:             "Cloudflare R2",
		DefaultRegion:    "auto",
		EndpointTemplate: "https://{account_id}.r2.cloudflarestorage.com",
		ForcePathStyle:   true,
	},
	"b2": {
		Driver:           "b2",
		Name:             "Backblaze B2",
		DefaultRegion:    "us-west-004",
		EndpointTemplate: "https://s3.{region}.backblazeb2.com",
		ForcePathStyle:   false,
	},
	"qiniu": {
		Driver:           "qiniu",
		Name:             "七牛云 Kodo",
		DefaultRegion:    "cn-east-1",
		EndpointTemplate: "https://s3-{region}.qiniucs.com",
		ForcePathStyle:   false,
	},
}

func s3PresetFor(driver string) (s3PresetSpec, bool) {
	spec, ok := s3PresetSpecs[normalizeDriver(driver)]
	return spec, ok
}

func renderPresetEndpoint(spec s3PresetSpec, region, accountID string) string {
	ep := spec.EndpointTemplate
	if spec.Driver == "oss" && strings.HasPrefix(region, "oss-") {
		ep = "https://{region}.aliyuncs.com"
	}
	ep = strings.ReplaceAll(ep, "{region}", region)
	ep = strings.ReplaceAll(ep, "{account_id}", accountID)
	return ep
}

func (r *Registry) presetS3ConfigForPolicy(row *policyRow, opts map[string]any, creds map[string]string) config.S3Config {
	spec, _ := s3PresetFor(row.Driver)
	region := strings.TrimSpace(row.Region)
	if region == "" {
		region = optionString(opts, "region")
	}
	if region == "" {
		region = spec.DefaultRegion
	}
	if spec.Driver == "r2" && region == "" {
		region = "auto"
	}
	accountID := optionString(opts, "account_id", "accountid", "account")
	if accountID == "" {
		accountID = credValue(creds, "account_id", "accountid", "account")
	}
	endpoint := strings.TrimSpace(row.Endpoint)
	if endpoint == "" {
		endpoint = optionString(opts, "endpoint")
	}
	if endpoint == "" {
		endpoint = renderPresetEndpoint(spec, region, accountID)
	}
	forcePathStyle := spec.ForcePathStyle
	if v, ok := optionBool(opts, "force_path_style", "path_style", "pathstyle"); ok {
		forcePathStyle = v
	}
	cfg := config.S3Config{
		Enabled:         true,
		Endpoint:        endpoint,
		Region:          region,
		Bucket:          strings.TrimSpace(row.Bucket),
		Prefix:          row.Prefix,
		ForcePathStyle:  forcePathStyle,
		AccessKeyID:     credValue(creds, "access_key", "access_key_id", "accesskey", "accesskeyid"),
		SecretAccessKey: credValue(creds, "secret_key", "secret_access_key", "secretkey", "secretaccesskey", "secret"),
	}
	if r != nil && r.cfg != nil {
		if cfg.AccessKeyID == "" {
			cfg.AccessKeyID = strings.TrimSpace(r.cfg.S3.AccessKeyID)
		}
		if cfg.SecretAccessKey == "" {
			cfg.SecretAccessKey = strings.TrimSpace(r.cfg.S3.SecretAccessKey)
		}
	}
	return cfg
}

func normalizePrefix(prefix string) string {
	p := strings.TrimLeft(strings.TrimSpace(prefix), "/")
	if p != "" && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}
