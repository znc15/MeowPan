# MeowPan 前端移植契约

目标：把 `C:/Users/littl/Downloads/cloudvault_material_design_3.html`（下称“原型”）逐像素移植成 React 应用。
视觉基准：`K:/MeowPan/reference-shots/*.png`（原型实拍，1440×900；`*-dark` 为暗色；`phone-*`/`tablet-*` 为响应式）。
工程：`K:/MeowPan/app`（Vite + React 19 + TypeScript + Tailwind 3.4.17）。

## 铁律

1. **类是逐字复制的**。原型里的 `class="..."` 原样搬进 `className`，不改间距、颜色、圆角、字号、字重、层级顺序。不得“优化”设计。
2. **文案逐字复制的**。中文文案、数字、单位、标点全部保持一致（含 `·`、全角括号）。
3. **结构逐字复制的**。`div` 层级、`hidden sm:flex` 这类响应式可见性、`aria-*`、`title`、`role` 都保留。
4. 图标：`<i data-lucide="x" class="h-4 w-4"></i>` → `<Icon name="x" className="h-4 w-4" />`（`@/components/ui/Icon`）。
5. 内联样式：`style="background-color: var(--md-primary);"` → `style={{ backgroundColor: 'var(--md-primary)' }}`。
6. 原型里 `id="xxx"` 的元素，移植后同样保留 `id`（截图脚本和交互测试依赖它）。
7. 原型里由 JS 生成的 HTML（`innerHTML = ...`）同样要变成 JSX，类名一致。
8. 不改 `src/styles/tokens.css`（原型样式原文，唯一来源）、不改 `tailwind.config.js`、不改 `src/lib/*`（需要新字段时在报告里说明，由主控改）。
9. 不新增依赖。不用 `any`（必要时 `unknown` + 收窄）。不加新 CSS 文件。
10. 只用中文文案，不移植 i18n 字典（英文分支可省略，但界面默认中文）。

## 目录与别名

- `@/` → `src/`（tsconfig paths 已配置，vite 未配 alias；**只用相对路径导入**，避免解析问题）。
- 共享层（禁止修改）：
  - `src/lib/types.ts` 全部类型
  - `src/lib/fixtures.ts` 种子数据（STORAGE_POLICIES / INITIAL_FILES / INITIAL_SHARES / INITIAL_TASKS / INITIAL_TRASH / INITIAL_WEBDAV / ALL_TAGS / USER / SESSIONS / PLANS / STORAGE_PACKS / PURCHASED_PACKS / ORDERS / FOLDER_COLORS / FOLDER_EMOJIS）
  - `src/lib/format.ts`（`formatBytes` / `getFileMeta` / `guessFileType` / `nowFormatted` / `randomCode`）
  - `src/lib/store.tsx`（`useApp`）
  - `src/components/ui/Icon.tsx`

## useApp() API

```ts
const {
  state,                       // AppState，字段见 src/lib/store.tsx
  set,                         // set('nav', 'files') / set('selectedIds', prev => new Set(prev))
  patch,                       // patch({ nav: 'files', overlay: null })
  toast,                       // toast('已复制') / toast('失败', 'error')
  openModal, closeModal,       // openModal(<div>...</div>)：渲染在 #modal-root 内，外层已是 .md-dialog max-w-lg
  openMenu, closeMenu,         // openMenu(x, y, [{ icon, label, onClick, danger?, divider? }])
  openOverlay, closeOverlay,   // 'home' | 'share' | 'auth' | 'download' | 'docs'
  goNav,                       // 切顶层页面并关掉 overlay
} = useApp();
```

`AppState` 关键字段：`nav`(NavKey) `overlay` `currentFolderId` `viewMode` `sortBy` `sortDir` `search` `activeTag` `advType` `advPolicy` `advSize` `listCols` `selectedIds` `inspectedId` `inspectorTab` `docFilter` `mediaFilter` `shareFilter` `taskFilter` `settingsTab` `transfers` `theme` `seed` `shape` `density` `locale` `railMode` `defaultPolicy` `quotaUsedGB` `quotaTotalGB` `membership` `plans` `storagePacks` `purchasedPacks` `orders` `billingCycle` `notifications` `settings` `activeShareOverlayId` `shareUnlockedIds` `files` `shares` `tasks` `trash` `webdavAccounts` `user` `sessions`。

## 渲染位置

`src/App.tsx` 已固定骨架：

- `Sidebar` / `Topbar` / `MobileNav` / `TransferWidget`：布局层
- `SheetHeader`：主卡片顶部（面包屑 + 计数 + 排序 + 移动端视图切换 + 清空回收站）
- `PageBody`：按 `state.nav` 渲染 `pages/**`
- `SelectionBar` + `InspectorPanel`：仅 `nav === 'files'` 时渲染
- overlay：按 `state.overlay` 渲染 `overlays/**`

页面组件只需返回 `#main-content` 内的内容（回收站页额外依赖 `SheetHeader` 里的清空按钮）。

## 原型源码定位（行号为近似值，用 read 工具按范围读）

| 区域 | 行号 |
|---|---|
| tokens.css（已抽取） | 33–976 |
| 侧边栏 + 侧栏菜单 | 978–1112 |
| 顶栏（搜索/筛选/存储策略/视图切换/外观/通知/头像菜单） | 1113–1290 |
| 主卡片骨架 + 面包屑 + 排序 + tag 栏 | 1291–1338 |
| 右侧详情面板骨架 + 多选条 | 1339–1385 |
| 传输队列浮层 | 1391–1410 |
| 访客分享页 overlay | 1410–1433 |
| 产品首页 overlay | 1433–1824 |
| 登录/注册 overlay | 1824–2004 |
| 客户端下载 overlay | 2007–2219 |
| 二次开发文档 overlay | 2219–2402 |
| 移动端底部 dock | 2402–2424 |
| 数据种子 | 2431–2750 |
| 外观（initAppearance/applyAppearance） | 2882–3012 |
| i18n 字典 | 3037–3145 |
| 计费页 | 3175–3549 |
| renderAll / 侧栏徽标 / 存储策略下拉 / 面包屑 / 子工具栏 | 3549–3745 |
| 主内容路由 + 空状态 | 3745–3831 |
| 文件网格 | 3831–3922 |
| 文件列表 | 3922–4008 |
| 图片页 | 4008–4061 |
| 文档页 | 4061–4105 |
| 影音页 | 4105–4149 |
| 分享页 | 4149–4211 |
| 离线任务页 | 4211–4356 |
| 回收站页 | 4356–4402 |
| 设置页 | 4402–4548 |
| 个人中心 | 4548–4669（含重复定义，以 4669 后的为准） |
| 分享落地页 | 4848–5078 |
| 首页套餐区 | 5078–5189 |
| 主题扫掠动效 | 5189–5217 |
| overlay 路由 / 首页 / 登录 | 5217–5350 |
| 多选条 / 详情面板 | 5350–5626 |
| 传输队列渲染 | 5626–5700 |
| 右键菜单 / 模态框 | 5700–6000 |
| 事件绑定（点击/键盘/拖拽） | 6000–7504 |

## 交互范围（必须可用的最小集）

- 导航：侧栏 / 移动 dock / 头像菜单切页；`nav` 状态驱动。
- 文件：网格⇄列表、文件夹进入与面包屑回退、类型/标签/搜索筛选、排序、多选（含全选、Shift 连选可选）、右键菜单、详情面板三个 tab、分享/重命名/删除/移动至少给出 `toast` 反馈。
- 主题：明暗切换（顶栏按钮）、seed 取色、shape、density 至少能写回 `state` 并生效。
- 弹窗/提示/右键菜单：用 `openModal` / `toast` / `openMenu`。
- 其余页面：筛选 chip、tab 切换、开关、复制按钮（`navigator.clipboard.writeText` + `toast`）。

## 验收

1. `cd K:/MeowPan/app && npx tsc -b --pretty false` 零错误（你的文件不允许引入新错误）。
2. 与 `reference-shots/` 对应截图对比：布局、间距、字号、颜色、圆角、图标、暗色一致。
3. 1440 / 768 / 390 三档不出现非预期横向溢出。

遇到原型里确实无法判断的行为（例如某个按钮的完整业务流），保留原型视觉、绑定最接近的 `toast` 或状态变化，并在最终汇报里列出。
