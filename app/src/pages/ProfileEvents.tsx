import { useState } from 'react';
import { api } from '../lib/api';
import { useApp } from '../lib/store';
import { useResource, when } from '../lib/resources';
import Pagination from '../components/ui/Pagination';
import FileHistoryDialog from '../features/FileHistoryDialog';
import { ProfileEmpty, ProfileReadout } from './ProfileShared';
import { isNonChineseLocale } from '../lib/appearance';

const ACTIONS: Record<string, [string, string]> = {
  'auth.login': ['登录', 'Signed in'],
  'auth.logout': ['退出登录', 'Signed out'],
  'auth.register': ['注册账号', 'Account registered'],
  'auth.account_switch': ['切换本机账号', 'Switched local account'],
  'auth.account_remove': ['移除本机账号', 'Removed local account'],
  'auth.profile_update': ['更新个人资料', 'Updated profile'],
  'auth.password_reset': ['重置密码', 'Password reset'],
  'auth.password_reset_request': ['申请密码重置', 'Password reset requested'],
  'auth.password_change': ['修改密码', 'Changed password'],
  'auth.session_revoke': ['下线登录会话', 'Revoked session'],
  'auth.identity_unlink': ['解绑第三方登录', 'Unlinked sign-in'],
  'token.create': ['创建 API Token', 'Created API token'],
  'totp.setup': ['获取两步验证密钥', 'Started two-step setup'],
  'totp.verify': ['开启两步验证', 'Enabled two-step verification'],
  'totp.disable': ['关闭两步验证', 'Disabled two-step verification'],
  'file.upload': ['上传文件', 'Uploaded file'],
  'file.update': ['更新文件', 'Updated file'],
  'file.rename': ['重命名文件', 'Renamed file'],
  'file.move': ['移动文件', 'Moved file'],
  'file.copy': ['复制文件', 'Copied file'],
  'file.trash': ['移至回收站', 'Moved to trash'],
  'file.delete': ['删除文件', 'Deleted file'],
  'file.undo': ['撤销文件操作', 'Undid file change'],
  'file.markdown.create': ['新建文档', 'Created document'],
  'file.dav_lock': ['WebDAV 锁定文件', 'Locked file over WebDAV'],
  'file.dav_unlock': ['WebDAV 解除锁定', 'Unlocked file over WebDAV'],
  'file.extract': ['解压文件', 'Extracted archive'],
  'file.version_policy': ['调整版本保留', 'Changed version history'],
  'file.office_edit': ['在线编辑文档', 'Edited document online'],
  'file.office_save': ['保存在线文档', 'Saved online document'],
  'file.office_view': ['在线预览文档', 'Viewed document online'],
  'folder.create': ['新建文件夹', 'Created folder'],
  'folder.policy': ['调整文件夹存储策略', 'Changed folder storage policy'],
  'upload.create': ['发起上传', 'Started upload'],
  'upload.cancel': ['取消上传', 'Canceled upload'],
  'category.create': ['新建分类', 'Created category'],
  'category.rename': ['重命名分类', 'Renamed category'],
  'category.delete': ['删除分类', 'Deleted category'],
  'category.add': ['添加分类项目', 'Added items to category'],
  'category.remove': ['移出分类项目', 'Removed items from category'],
  'saved_search.create': ['保存搜索', 'Saved a search'],
  'saved_search.rename': ['重命名已保存搜索', 'Renamed saved search'],
  'saved_search.delete': ['删除已保存搜索', 'Deleted saved search'],
  'share.create': ['创建分享', 'Created share'],
  'share.revoke': ['撤销分享', 'Revoked share'],
  'share.reset_code': ['更新提取码', 'Reset access code'],
  'share.access': ['调整分享权限', 'Updated share access'],
  'share.update': ['更新分享', 'Updated share'],
  'share.delete': ['删除分享', 'Deleted share'],
  'share.save': ['转存分享文件', 'Saved shared file'],
  'share.expiry.update': ['调整分享有效期', 'Updated share expiry'],
  'share.collection.update': ['调整分享合集', 'Updated share collection'],
  'trash.restore': ['还原文件', 'Restored from trash'],
  'trash.purge': ['彻底删除文件', 'Deleted permanently'],
  'trash.empty': ['清空回收站', 'Emptied trash'],
  'trash.purge_expired': ['清理过期回收站项目', 'Cleared expired trash'],
  'job.create': ['创建任务', 'Created task'],
  'job.cancel': ['取消任务', 'Canceled task'],
  'job.pause': ['暂停任务', 'Paused task'],
  'job.resume': ['继续任务', 'Resumed task'],
  'job.retry': ['重试任务', 'Retried task'],
  'order.create': ['创建订单', 'Created order'],
  'order.pay': ['支付订单', 'Paid order'],
  'order.cancel': ['取消订单', 'Canceled order'],
  'order.refund': ['订单退款', 'Refunded order'],
};

const ACTION_PREFIXES: [string, [string, string]][] = [
  ['file.', ['文件操作', 'File activity']],
  ['folder.', ['文件夹操作', 'Folder activity']],
  ['upload.', ['上传操作', 'Upload activity']],
  ['category.', ['分类整理', 'Category change']],
  ['saved_search.', ['保存的搜索', 'Saved search']],
  ['share.', ['分享操作', 'Share activity']],
  ['trash.', ['回收站操作', 'Trash activity']],
  ['auth.', ['账号安全', 'Account security']],
  ['token.', ['API Token', 'API Token']],
  ['totp.', ['两步验证', 'Two-step verification']],
  ['job.', ['任务操作', 'Task activity']],
  ['admin.', ['管理操作', 'Administration']],
  ['user.', ['用户管理', 'User management']],
  ['group.', ['用户组管理', 'Group management']],
  ['policy.', ['存储策略', 'Storage policy']],
  ['settings.', ['系统设置', 'System settings']],
  ['provider.', ['登录设置', 'Sign-in settings']],
  ['login.', ['登录设置', 'Sign-in settings']],
  ['announcement.', ['公告管理', 'Announcements']],
  ['report.', ['举报处理', 'Reports']],
  ['appeal.', ['申诉处理', 'Appeals']],
  ['billing.', ['计费设置', 'Billing']],
  ['order.', ['订单操作', 'Orders']],
  ['codes.', ['兑换码管理', 'Redeem codes']],
  ['quota.', ['配额调整', 'Quota change']],
  ['audit.', ['审计管理', 'Audit log']],
];

const ERRORS: Record<string, [string, string]> = {
  INVALID_ARGUMENT: ['输入信息有误', 'Check the details you entered'],
  SESSION_EXPIRED: ['登录已过期', 'Session expired'],
  PERMISSION_DENIED: ['权限不足', 'Permission denied'],
  RESOURCE_NOT_FOUND: ['内容不存在或已移除', 'Item not found'],
  NAME_CONFLICT: ['名称冲突', 'Name already exists'],
  QUOTA_EXCEEDED: ['存储空间不足', 'Storage full'],
  VERSION_CONFLICT: ['内容已变更', 'Item changed'],
  DRIVE_REAUTH_REQUIRED: ['需要重新授权云盘', 'Cloud drive needs reconnecting'],
  RATE_LIMITED: ['请求过于频繁', 'Too many requests'],
  PROVIDER_ERROR: ['服务提供方出错', 'Provider error'],
  STORAGE_UNAVAILABLE: ['存储暂不可用', 'Storage unavailable'],
  CURSOR_EXPIRED: ['列表已过期', 'List expired'],
  IDEMPOTENCY_CONFLICT: ['请求重复冲突', 'Duplicate request conflict'],
  INTERNAL_ERROR: ['服务出错，请稍后重试', 'Server error'],
  MFA_REQUIRED: ['需要验证码', 'Verification required'],
};

function actionLabel(action: string, en: boolean) {
  const exact = ACTIONS[action];
  if (exact) return exact[en ? 1 : 0];
  const prefix = ACTION_PREFIXES.find(([start]) => action.startsWith(start));
  if (prefix) return prefix[1][en ? 1 : 0];
  return en ? 'Account activity' : '账号操作';
}

function errorLabel(code: string, en: boolean) {
  const label = ERRORS[code];
  if (label) return label[en ? 1 : 0];
  return en ? 'Action failed' : '操作未完成';
}

export function Events() {
  const { state, openModal } = useApp();
  const { locale } = state;
  const en = isNonChineseLocale(locale);
  const zh = {
    title: '个人动态',
    fileHistory: '文件操作记录',
    empty: '暂无操作记录',
    levels: { info: '记录', warn: '提醒', error: '错误' },
  };
  const eng: typeof zh = {
    title: 'Activity',
    fileHistory: 'File history',
    empty: 'No activity yet',
    levels: { info: 'Info', warn: 'Warning', error: 'Error' },
  };
  const c = en ? eng : zh;
  const [params, setParams] = useState({ page: 1 });
  const events = useResource(api.auth.stats, params);
  return (
    <section className="mp-panel" aria-label={c.title} data-profile-section="events">
      <div className="mp-split">
        <h2>{c.title}</h2>
        <button
          id="profile-file-history"
          type="button"
          className="mp-button"
          onClick={() => openModal(<FileHistoryDialog />)}
        >
          {c.fileHistory}
        </button>
      </div>
      <ProfileReadout source={events}>
        {(data) =>
          data.recent_events.length ? (
            <>
              {data.recent_events.map((event) => (
                <div className="profile-item" key={event.id}>
                  <div className="profile-item-main">
                    <div className="profile-item-title">
                      <span
                        className={
                          'mp-pill ' +
                          (event.level === 'error'
                            ? 'mp-status-error'
                            : event.level === 'warn'
                              ? 'mp-status-warn'
                              : 'mp-status-info')
                        }
                      >
                        {c.levels[event.level]}
                      </span>
                      <h3>{actionLabel(event.action, en)}</h3>
                      {event.error_code && (
                        <span className="profile-error-text">
                          {errorLabel(event.error_code, en)}
                        </span>
                      )}
                    </div>
                  </div>
                  <time className="profile-time" dateTime={event.occurred_at}>
                    {when(event.occurred_at, locale)}
                  </time>
                </div>
              ))}
              <Pagination
                page={data.page ?? 1}
                pages={data.pages ?? 1}
                total={data.total}
                onChange={(page) => setParams({ page })}
              />
            </>
          ) : (
            <ProfileEmpty title={c.empty} />
          )
        }
      </ProfileReadout>
    </section>
  );
}
