package storage

import (
	"strings"

	"github.com/meowpan/server/internal/domain"
)

// Storage driver categories exposed by the driver catalog.
const (
	DriverCategoryLocal        = "local"
	DriverCategoryS3Compatible = "s3_compatible"
	DriverCategoryCloudNative  = "cloud_native"
	DriverCategoryRemote       = "remote"
)

// DriverField describes a policy form field for the admin UI.
type DriverField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Secret      bool     `json:"secret,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Description string   `json:"description,omitempty"`
	Default     any      `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// DriverCatalogItem describes one supported storage driver for policy forms.
type DriverCatalogItem struct {
	Driver       string          `json:"driver"`
	Name         string          `json:"name"`
	Category     string          `json:"category"`
	Description  string          `json:"description"`
	Capabilities map[string]bool `json:"capabilities"`
	Fields       []DriverField   `json:"fields"`
	OCIHint      string          `json:"oci_hint,omitempty"`
}

var supportedDriverOrder = []string{
	"local", "s3",
	"oss", "cos", "obs", "r2", "b2", "qiniu",
	"upyun", "remote", "webdav", "onedrive",
}

func normalizeDriver(driver string) string {
	return strings.ToLower(strings.TrimSpace(driver))
}

// SupportedDrivers returns the canonical list of the 12 Cloudreve storage drivers.
func SupportedDrivers() []string {
	return append([]string(nil), supportedDriverOrder...)
}

// IsSupportedDriver reports whether driver is one of the 12 supported drivers.
func IsSupportedDriver(driver string) bool {
	d := normalizeDriver(driver)
	if d == "local" || d == "s3" || d == "upyun" || d == "remote" || d == "webdav" || d == "onedrive" {
		return true
	}
	_, ok := s3PresetSpecs[d]
	return ok
}

func driverCapabilities(driver string) domain.DriverCapabilities {
	switch normalizeDriver(driver) {
	case "local":
		return (&LocalDriver{}).Capabilities()
	case "s3", "oss", "cos", "obs", "r2", "b2", "qiniu":
		return (&S3Driver{}).Capabilities()
	case "upyun":
		return (&UpyunDriver{}).Capabilities()
	case "remote":
		return (&RemoteDriver{}).Capabilities()
	case "webdav":
		return (&WebDAVDriver{}).Capabilities()
	case "onedrive":
		return (&OneDriveStorageDriver{}).Capabilities()
	default:
		return domain.DriverCapabilities{}
	}
}

// DriverCapabilitiesFor returns the default capability map for a driver.
func DriverCapabilitiesFor(driver string) map[string]bool {
	caps := driverCapabilities(driver)
	return map[string]bool{
		"multipart":   caps.Multipart,
		"range":       caps.Range,
		"copy":        caps.Copy,
		"presign":     caps.Presign,
		"stream_read": caps.StreamRead,
		"delete":      caps.Delete,
		"probe":       caps.Probe,
	}
}

func textField(key, label, placeholder string, required bool) DriverField {
	return DriverField{Key: key, Label: label, Type: "text", Required: required, Placeholder: placeholder}
}

func urlField(key, label, placeholder string, required bool) DriverField {
	return DriverField{Key: key, Label: label, Type: "url", Required: required, Placeholder: placeholder}
}

func secretField(key, label, placeholder string) DriverField {
	return DriverField{Key: key, Label: label, Type: "password", Secret: true, Placeholder: placeholder}
}

func boolField(key, label string, def bool) DriverField {
	return DriverField{Key: key, Label: label, Type: "boolean", Default: def}
}

func bucketField() DriverField {
	return textField("bucket", "存储桶", "bucket-name", true)
}

func prefixField() DriverField {
	return textField("prefix", "对象前缀", "meowpan/", false)
}

func secretRefField() DriverField {
	return DriverField{
		Key:         "secret_ref",
		Label:       "凭据引用",
		Type:        "text",
		Placeholder: "env:MEOWPAN_S3",
		Description: "环境变量前缀，读取 _ACCESS_KEY / _SECRET_KEY / _TOKEN / _PASSWORD 等变量",
	}
}

func regionField(def string) DriverField {
	f := textField("region", "区域", def, true)
	if def != "" {
		f.Default = def
	}
	return f
}

// DriverCatalog returns metadata, capabilities, and form field schemas for all 12 drivers.
func DriverCatalog() []DriverCatalogItem {
	items := []DriverCatalogItem{
		{
			Driver:       "local",
			Name:         "本机存储",
			Category:     DriverCategoryLocal,
			Description:  "使用本机 SSD/NVMe 目录保存对象与分片暂存文件",
			Capabilities: DriverCapabilitiesFor("local"),
			Fields: []DriverField{
				textField("endpoint", "存储目录", "默认使用数据目录 objects", false),
				prefixField(),
			},
		},
		{
			Driver:       "s3",
			Name:         "S3 兼容存储",
			Category:     DriverCategoryS3Compatible,
			Description:  "通用 Amazon S3、MinIO 与 Oracle Cloud OCI Object Storage S3 兼容端点",
			Capabilities: DriverCapabilitiesFor("s3"),
			OCIHint:      "Oracle Cloud OCI Object Storage S3 兼容端点格式为 https://<namespace>.compat.objectstorage.<region>.oraclecloud.com，Region 填写如 us-ashburn-1，建议启用 Path-Style",
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://s3.amazonaws.com", true),
				regionField("us-east-1"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", true),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "oss",
			Name:         "阿里云 OSS",
			Category:     DriverCategoryS3Compatible,
			Description:  "阿里云对象存储 OSS S3 兼容预设",
			Capabilities: DriverCapabilitiesFor("oss"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://oss-<region>.aliyuncs.com", false),
				regionField("cn-hangzhou"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", false),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "cos",
			Name:         "腾讯云 COS",
			Category:     DriverCategoryS3Compatible,
			Description:  "腾讯云对象存储 COS S3 兼容预设",
			Capabilities: DriverCapabilitiesFor("cos"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://cos.<region>.myqcloud.com", false),
				regionField("ap-guangzhou"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", false),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "obs",
			Name:         "华为云 OBS",
			Category:     DriverCategoryS3Compatible,
			Description:  "华为云对象存储 OBS S3 兼容预设",
			Capabilities: DriverCapabilitiesFor("obs"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://obs.<region>.myhuaweicloud.com", false),
				regionField("cn-north-4"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", false),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "r2",
			Name:         "Cloudflare R2",
			Category:     DriverCategoryS3Compatible,
			Description:  "Cloudflare R2 S3 兼容预设，Region 固定为 auto",
			Capabilities: DriverCapabilitiesFor("r2"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://<account_id>.r2.cloudflarestorage.com", false),
				textField("account_id", "账号 ID", "Cloudflare Account ID", false),
				regionField("auto"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", true),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "b2",
			Name:         "Backblaze B2",
			Category:     DriverCategoryS3Compatible,
			Description:  "Backblaze B2 S3 兼容预设",
			Capabilities: DriverCapabilitiesFor("b2"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://s3.<region>.backblazeb2.com", false),
				regionField("us-west-004"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", false),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "qiniu",
			Name:         "七牛云 Kodo",
			Category:     DriverCategoryS3Compatible,
			Description:  "七牛云对象存储 Kodo S3 兼容预设",
			Capabilities: DriverCapabilitiesFor("qiniu"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://s3-<region>.qiniucs.com", false),
				regionField("cn-east-1"),
				bucketField(),
				prefixField(),
				secretRefField(),
				boolField("force_path_style", "Path-Style 访问", false),
				secretField("access_key", "Access Key", "留空则使用凭据引用"),
				secretField("secret_key", "Secret Key", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "upyun",
			Name:         "又拍云 USS",
			Category:     DriverCategoryCloudNative,
			Description:  "又拍云 USS REST API，使用操作员与密码 Basic 认证",
			Capabilities: DriverCapabilitiesFor("upyun"),
			Fields: []DriverField{
				urlField("endpoint", "服务端点", "https://v0.api.upyun.com", false),
				bucketField(),
				prefixField(),
				secretRefField(),
				textField("operator", "操作员", "operator", false),
				secretField("password", "操作员密码", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "remote",
			Name:         "远程从机节点",
			Category:     DriverCategoryRemote,
			Description:  "通过 HMAC-SHA256 签名 HTTP 调用远程 MeowPan/从机节点存储",
			Capabilities: DriverCapabilitiesFor("remote"),
			Fields: []DriverField{
				urlField("endpoint", "节点端点", "http://<slave-host>:8080", true),
				textField("bucket", "命名空间", "可选", false),
				prefixField(),
				secretRefField(),
				textField("access_key", "Access Key", "可选", false),
				secretField("secret_key", "签名密钥", "留空则使用凭据引用"),
			},
		},
		{
			Driver:       "webdav",
			Name:         "WebDAV",
			Category:     DriverCategoryCloudNative,
			Description:  "WebDAV 存储后端，兼容 Alist、Nextcloud、坚果云与群晖 NAS",
			Capabilities: DriverCapabilitiesFor("webdav"),
			Fields: []DriverField{
				urlField("endpoint", "WebDAV 端点", "https://dav.example.com/dav", true),
				textField("bucket", "根目录", "可选，作为 WebDAV 根下的子目录", false),
				prefixField(),
				secretRefField(),
				textField("username", "用户名", "username", false),
				secretField("password", "密码", "留空则使用凭据引用"),
				secretField("token", "Bearer Token", "使用令牌认证时填写"),
				DriverField{Key: "auth_type", Label: "认证方式", Type: "select", Options: []string{"basic", "bearer"}, Default: "basic"},
			},
		},
		{
			Driver:       "onedrive",
			Name:         "Microsoft OneDrive / SharePoint",
			Category:     DriverCategoryCloudNative,
			Description:  "Microsoft Graph v1.0 存储策略，支持上传会话分片上传与刷新令牌",
			Capabilities: DriverCapabilitiesFor("onedrive"),
			Fields: []DriverField{
				urlField("endpoint", "Graph API 地址", "https://graph.microsoft.com/v1.0", false),
				prefixField(),
				secretRefField(),
				secretField("access_token", "访问令牌", "留空则使用刷新令牌"),
				secretField("refresh_token", "刷新令牌", "可选"),
				textField("client_id", "Client ID", "Azure 应用客户端 ID", false),
				secretField("client_secret", "Client Secret", "Azure 应用客户端密钥"),
				textField("tenant_id", "Tenant ID", "common", false),
				textField("drive_id", "Drive ID", "可选，默认使用 /me/drive", false),
				textField("site_id", "Site ID", "可选，SharePoint 站点 ID", false),
			},
		},
	}
	return items
}
