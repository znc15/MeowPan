export const reasons = {
  spam: '垃圾信息',
  infringement: '侵权',
  privacy: '泄露隐私',
  inappropriate: '不当内容',
  other: '其他',
};
export const targets: Record<string, string> = { share: '分享链接', user: '分享者' };
export const statuses: Record<string, string> = {
  pending: '待处理',
  resolved: '已处理',
  dismissed: '已驳回',
  revoked: '已撤销分享',
};

export interface Appeal {
  status: 'pending' | 'accepted' | 'rejected';
  reason: string;
  result: string;
  created_at: string;
  reviewed_at: string | null;
}

export interface OwnerReport {
  id: string;
  target: 'share' | 'user';
  file_name: string;
  status: 'resolved' | 'revoked';
  reviewed_at: string | null;
  owner_message: string;
  appeal: Appeal | null;
}

export function reportLabels(en: boolean) {
  return en
    ? {
        reasons: {
          spam: 'Spam',
          infringement: 'Infringement',
          privacy: 'Privacy violation',
          inappropriate: 'Inappropriate content',
          other: 'Other',
        },
        targets: { share: 'Share link', user: 'Share owner' },
        statuses: {
          pending: 'Pending',
          resolved: 'Resolved',
          dismissed: 'Dismissed',
          revoked: 'Link revoked',
        },
        appeals: {
          pending: 'Appeal pending',
          accepted: 'Appeal accepted',
          rejected: 'Appeal rejected',
        },
        removed: 'File unavailable',
      }
    : {
        reasons,
        targets,
        statuses,
        appeals: { pending: '待处理申诉', accepted: '申诉已通过', rejected: '申诉已驳回' },
        removed: '文件不可用',
      };
}
