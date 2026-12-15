# MeowPan Web

CloudVault Material Design 3 网盘工作台的 React 实现。视觉基准是 `cloudvault_material_design_3.html`（原型），逐页 1:1 移植。

## 命令

```bash
npm install
npm run dev          # http://localhost:5183
npm run build        # tsc -b && vite build
npm run typecheck
npm run shots:reference   # 用本地 Chrome 截原型 27 张，输出 reference-shots/
npm run shots:app         # 截当前实现，输出 app-shots/
npm run diff              # 像素差对比，输出 diff/*-diff.png 与差异率
npm run smoke             # 13 项交互冒烟（导航/视图/面包屑/多选/主题/菜单/设置 tab/分享解锁/移动端 dock）
```

`shots:*` 需要 `dev` 正在 5183 运行。

## 结构

```
src/
  lib/            store.tsx(状态与 UI 宿主) select.ts(原型 filter 移植) fixtures.ts types.ts format.ts shot.ts
  components/
    ui/Icon.tsx   lucide 图标注册表（kebab 名 → 组件）
    layout/       Sidebar Topbar MobileNav SheetHeader TransferWidget
    files/        FileGrid FileList InspectorPanel SelectionBar FileDialogs fileUtils
  pages/          files/ categories/ SharesPage TasksPage BillingPage TrashPage SettingsPage ProfilePage
  overlays/       HomeOverlay AuthOverlay DownloadOverlay ApiDocsOverlay ShareOverlay
  styles/         tokens.css（原型 <style> 原文，未改） tailwind.css
```

状态集中在 `src/lib/store.tsx`（`useApp()`），页面只读 state；筛选与排序逻辑统一走 `src/lib/select.ts`，避免各页重复实现。

## 保真基线

27 个页面/场景逐像素比对（1440×900 明暗两套 + 768/390 响应式）：全部 ≤0.12%，其中 20 个场景 0.00–0.01%。截图前 `window.__shot` 会关闭入场动画（与原型截图驱动 `renderAll(false)` 对齐），否则 `md-stagger` 的 transform 会造成 1–2% 的假差异。

交互冒烟 23 项全绿：首屏首页 → 进入工作台、导航、网格/列表、V 快捷键、真实上传（3 秒内落盘到目录）、双击进目录、面包屑回退、多选条、明暗切换、头像菜单、设置 tab、分享解锁（含错误提取码）、Ctrl+K 命令面板跳转与新建文件夹、计费收银台下单、移动端 dock。

## 交互能力

命令面板（Ctrl/Cmd+K，页面/文件/快捷操作三组，↑↓/Enter/Esc）、单键快捷键（`V` 切视图、`I` 切详情栏、`N` 新建文件夹）、拖放上传、上传与离线下载的进度推进、批量移动/复制/分享/压缩、回收站整树还原、模拟收银台（支付/失败/取消/重试）。

## 与原型的有意差异

- 只保留简体中文，不移植 i18n 字典（语言入口不再假装切换成功）。
- 上传、新建文件夹/Markdown、离线下载、收银台均为前端模拟流程（本地状态 + 定时器），不接后端。
- 访客分享页不显示测试提取码（原型的演示提示）。
- 主题切换未移植对角扫掠过场与波纹扩散，静态视觉一致。
