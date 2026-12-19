import { ArrowLeft, ExternalLink, Monitor, Smartphone, Terminal } from 'lucide-react';
import ThemeButton from '../components/ui/ThemeButton';
import { CopyValue } from '../components/ui/Common';
import { useApp } from '../lib/store';
import { apiUrl } from '../lib/api';
const apps = [
  [
    'RaiDrive',
    'Windows',
    'https://www.raidrive.com/download',
    '点击添加，选择 NAS 下的 WebDAV。填写站点域名、端口与路径 /dav/，输入独立账号和密码后连接。',
  ],
  [
    'Finder',
    'macOS',
    'https://support.apple.com/zh-cn/guide/mac-help/mchlp1140/mac',
    '按 ⌘ K 打开“连接服务器”，粘贴挂载地址。选择“注册用户”，输入 WebDAV 凭证。',
  ],
  [
    'Cyberduck',
    'macOS / Windows',
    'https://cyberduck.io/download/',
    '新建连接，选择与站点协议一致的 WebDAV，输入主机与凭证，在更多选项中将路径设为 /dav/。',
  ],
  [
    'Infuse',
    'iPhone / iPad / Apple TV',
    'https://firecore.com/infuse',
    '在“添加文件”中选择 WebDAV，填写服务器和独立凭证，将路径设为 /dav/，保存后选择媒体目录。',
  ],
  [
    'Rclone',
    '命令行',
    'https://rclone.org/downloads/',
    '运行 rclone config 新建 remote，类型选 webdav，URL 填挂载地址，供应商选 other，按提示输入 WebDAV 凭证。',
  ],
];
export default function DownloadOverlay() {
  const { state, set, goNav, openOverlay, navigatePath } = useApp();
  return (
    <div id="download-page-overlay" className="md-shell fixed inset-0 z-50 overflow-y-auto">
      <main className="mp-stack mx-auto max-w-5xl px-5 pb-16">
        <header className="mp-split py-5">
          <button
            className="mp-text"
            onClick={() => (state.authenticated ? goNav('files') : openOverlay('home'))}
          >
            <ArrowLeft size={18} />
            {state.brand}
          </button>
          <ThemeButton className="mp-text" />
        </header>
        <h1 className="text-2xl font-semibold">客户端下载与挂载</h1>
        {state.features.windows_sync_available && (
          <section className="mp-panel !bg-[var(--md-surface-sheet)]">
            <div className="mp-split">
              <h2>MeowPan Windows 同步</h2>
              <a
                className="mp-button"
                href={apiUrl('/api/v1/desktop/windows')}
                download="MeowPan.Sync.exe"
              >
                <Monitor size={16} /> 下载 Windows x64 版
              </a>
            </div>
            <p>首次同步建议选择空文件夹。填写下方站点地址，使用个人中心创建的读写 API 令牌连接。</p>
            <CopyValue
              text={new URL(apiUrl('/'), window.location.origin).href.replace(/\/$/, '')}
            />
          </section>
        )}
        <section className="mp-panel !bg-[var(--md-surface-sheet)]">
          <div className="mp-split">
            <h2>WebDAV 挂载地址</h2>
            <button
              className="mp-button"
              onClick={() => {
                set('profileTab', 'dav');
                if (state.authenticated) goNav('profile');
                else {
                  set('authMode', 'login');
                  openOverlay('auth');
                  navigatePath('/login?redirect=' + encodeURIComponent('/profile#dav'));
                }
              }}
            >
              {state.authenticated ? '创建 WebDAV 账号' : '登录并创建 WebDAV 账号'}
            </button>
          </div>
          <CopyValue text={new URL(apiUrl('/dav/'), window.location.origin).href} />
        </section>
        <div className="mp-grid">
          {apps.map(([name, os, href, guide]) => {
            const Icon = name === 'Infuse' ? Smartphone : name === 'Rclone' ? Terminal : Monitor;
            return (
              <section key={name} className="mp-panel !flex flex-col !bg-[var(--md-surface-sheet)]">
                <div className="mp-row">
                  <span className="mdui-block-primary grid h-11 w-11 place-items-center rounded-2xl">
                    <Icon size={20} />
                  </span>
                  <div>
                    <h2>{name}</h2>
                    <small>{os}</small>
                  </div>
                </div>
                <p>{guide}</p>
                <a
                  href={href}
                  className="mp-text mt-auto self-start"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {name === 'Finder' ? '查看指南' : '前往下载'}
                  <ExternalLink size={14} />
                </a>
              </section>
            );
          })}
        </div>
      </main>
    </div>
  );
}
