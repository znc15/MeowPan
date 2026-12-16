const labels: Record<string, string> = {
  local: '本地存储',
  remote: '远程从机',
  s3: 'S3 / OCI',
  oss: '阿里云 OSS',
  cos: '腾讯云 COS',
  obs: '华为云 OBS',
  r2: 'Cloudflare R2',
  b2: 'Backblaze B2',
  qiniu: '七牛云 Kodo',
  upyun: '又拍云 USS',
  google_drive: 'Google Drive',
  onedrive: 'OneDrive / SharePoint',
  dropbox: 'Dropbox',
  box: 'Box',
  yandex_disk: 'Yandex Disk',
  webdav: 'WebDAV',
};
export function storageDriverLabel(driver?: string) {
  return driver ? (labels[driver] ?? driver) : '未知驱动';
}
