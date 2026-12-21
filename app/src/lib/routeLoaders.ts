export const workspaceLoaders = {
  images: () => import('../pages/categories/ImagesPage'),
  docs: () => import('../pages/categories/DocLibraryPage'),
  media: () => import('../pages/categories/MediaPage'),
  shares: () => import('../pages/SharesPage'),
  tasks: () => import('../pages/TasksPage'),
  billing: () => import('../pages/BillingPage'),
  trash: () => import('../pages/TrashPage'),
  settings: () => import('../pages/SettingsPage'),
  profile: () => import('../pages/ProfilePage'),
  admin: () =>
    Promise.all([import('../pages/admin/AdminGate'), import('../pages/admin/AdminShell')]),
  command: () => import('../components/CommandPalette'),
  inspector: () => import('../components/files/InspectorPanel'),
  spaceReport: () => import('../features/SpaceReport'),
  transferWidget: () => import('../components/layout/TransferWidget'),
} as const;

export const adminSectionLoaders = {
  overview: () => import('../pages/admin/Overview'),
  users: () => import('../pages/admin/Users'),
  groups: () => import('../pages/admin/Groups'),
  oauth: () => import('../pages/admin/OAuthProviders'),
  storages: () => import('../pages/admin/Storages'),
  files: () => import('../pages/admin/Files'),
  shares: () => import('../pages/admin/Shares'),
  reports: () => import('../pages/admin/Reports'),
  announcements: () => import('../pages/admin/Announcements'),
  trash: () => import('../pages/admin/Trash'),
  settings: () => import('../pages/admin/Settings'),
  billing: () => import('../pages/admin/Billing'),
  tasks: () => import('../pages/admin/Tasks'),
  logs: () => import('../pages/admin/Logs'),
} as const;
