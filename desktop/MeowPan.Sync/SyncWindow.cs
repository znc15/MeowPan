using System.Diagnostics;
using System.Drawing.Drawing2D;

namespace MeowPan.Sync;

internal sealed class SyncWindow : Form
{
    private readonly Workspace workspace;
    private readonly TextBox server, root, token, remote;
    private readonly CheckBox demand, notify;
    private readonly Label status;
    private readonly Button start, browse, open, unlink;
    private readonly NotifyIcon tray;
    private readonly ToolTip tips = new();
    private CancellationTokenSource? running;
    private bool busy, closing;
    private static readonly Color Blue = Color.FromArgb(13, 116, 206);
    private static readonly Color Ink = Color.FromArgb(17, 50, 100);
    private static readonly Color Tint = Color.FromArgb(230, 244, 254);
    private static readonly Color Red = Color.FromArgb(206, 44, 49);

    public SyncWindow(Workspace workspace)
    {
        this.workspace = workspace;
        Text = "MeowPan 同步";
        AutoScaleMode = AutoScaleMode.Dpi;
        AutoScaleDimensions = new(96, 96);
        ClientSize = new(544, 526);
        Font = new("Microsoft YaHei UI", 14, GraphicsUnit.Pixel);
        ForeColor = Ink;
        BackColor = Color.FromArgb(244, 250, 255);
        FormBorderStyle = FormBorderStyle.FixedSingle;
        MaximizeBox = false;
        StartPosition = FormStartPosition.CenterScreen;
        var title = LabelAt("文件夹同步", 28, 20, 400, 38);
        title.Font = new(Font.FontFamily, 24, FontStyle.Bold, GraphicsUnit.Pixel);
        server = Field("站点地址", "https://pan.example.com", 76, 488);
        root = Field("本地文件夹", "", 154, 382);
        browse = ActionAt("选择", 422, 176, 94, false);
        remote = Field("云端目录 ID", "root", 232, 260);
        token = Field("读写 API 令牌", "", 310, 488);
        token.UseSystemPasswordChar = true;
        demand = new CheckBox { Text = "按需下载", Left = 326, Top = 256, Width = 180, Height = 32 };
        Controls.Add(demand);
        status = LabelAt("", 28, 382, 488, 36);
        status.Font = new(Font.FontFamily, 12, GraphicsUnit.Pixel);
        notify = new CheckBox { Text = "Windows 通知", Left = 28, Top = 424, Width = 200, Height = 32, Checked = true };
        tips.SetToolTip(notify, "同步完成、发现冲突或同步失败时显示系统通知");
        Controls.Add(notify);
        tray = new NotifyIcon
        {
            Icon = SystemIcons.Application, Text = "MeowPan 同步", Visible = true,
            ContextMenuStrip = TrayMenu(),
        };
        tray.DoubleClick += (_, _) => Restore();
        open = ActionAt("打开文件夹", 28, 466, 118, false);
        unlink = ActionAt("解除绑定", 154, 466, 104, false);
        start = ActionAt("开始同步", 386, 466, 130, true);
        AcceptButton = start;
        browse.Click += (_, _) =>
        {
            using var dialog = new FolderBrowserDialog { InitialDirectory = root.Text };
            if (dialog.ShowDialog(this) == DialogResult.OK) root.Text = dialog.SelectedPath;
        };
        open.Click += (_, _) =>
        {
            if (Directory.Exists(root.Text)) Process.Start(new ProcessStartInfo(root.Text) { UseShellExecute = true });
            else SetStatus("本地文件夹已断开", true);
        };
        start.Click += async (_, _) => await Toggle();
        unlink.Click += async (_, _) =>
        {
            string message = demand.Checked ? "下载全部占位文件并解除绑定？" : "解除绑定并保留本地文件？";
            if (MessageBox.Show(this, message, Text, MessageBoxButtons.OKCancel, MessageBoxIcon.Question) != DialogResult.OK) return;
            busy = true;
            RefreshControls();
            SetStatus("正在解除绑定");
            try
            {
                await Task.Run(workspace.Unlink);
                SetStatus("已解除绑定");
            }
            catch (Exception e) { SetStatus(e.Message, true); }
            finally { busy = false; RefreshControls(); }
        };
        FormClosing += (_, e) =>
        {
            if (busy || running != null)
            {
                e.Cancel = true;
                closing = true;
                running?.Cancel();
                SetStatus("正在保存同步状态");
            }
        };
        // A surviving NotifyIcon leaves a ghost tray icon behind until logout.
        FormClosed += (_, _) =>
        {
            tray.Visible = false;
            tray.Dispose();
            tips.Dispose();
        };
        bool bound = workspace.Configured;
        if (bound)
        {
            var cfg = workspace.Load();
            server.Text = cfg.Server;
            root.Text = cfg.Root;
            remote.Text = cfg.Remote;
            demand.Checked = cfg.OnDemand;
            Shown += async (_, _) => await Toggle();
        }
        else
        {
            root.Text = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), "MeowPan");
            remote.Text = "root";
        }
        RefreshControls();
    }

    private ContextMenuStrip TrayMenu()
    {
        var menu = new ContextMenuStrip();
        menu.Items.Add("显示窗口", null, (_, _) => Restore());
        menu.Items.Add(new ToolStripSeparator());
        menu.Items.Add("退出", null, (_, _) => { closing = false; Close(); });
        return menu;
    }

    private void Restore()
    {
        Show();
        if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
        Activate();
    }

    /// <summary>Runs a tray balloon on the UI thread for one engine notice.</summary>
    private void OnNoticed(SyncNotice notice)
    {
        if (IsDisposed || !notify.Checked) return;
        if (InvokeRequired)
        {
            try { BeginInvoke(() => ShowNotice(notice)); }
            catch (InvalidOperationException) { /* the window was disposed mid-pass */ }
            return;
        }
        ShowNotice(notice);
    }

    private void ShowNotice(SyncNotice notice)
    {
        if (IsDisposed || !notify.Checked) return;
        var (title, icon) = notice.Kind switch
        {
            SyncNoticeKind.Conflict => ("MeowPan 同步冲突", ToolTipIcon.Warning),
            SyncNoticeKind.Error => ("MeowPan 同步失败", ToolTipIcon.Error),
            _ => ("MeowPan 同步完成", ToolTipIcon.Info),
        };
        // Keep the balloon text within the shell's limit so it is not truncated.
        string message = notice.Message.Length > 255 ? notice.Message[..252] + "..." : notice.Message;
        tray.ShowBalloonTip(4000, title, message, icon);
    }

    private async Task Toggle()
    {
        if (running != null)
        {
            start.Enabled = false;
            running.Cancel();
            return;
        }
        var (url, path, id, onDemand, key) =
            (server.Text.Trim(), root.Text.Trim(), remote.Text.Trim(), demand.Checked, token.Text.Trim());
        if (!workspace.Configured && key.Length == 0)
        {
            SetStatus("请填写个人中心创建的读写 API 令牌", true);
            token.Focus();
            return;
        }
        busy = true;
        RefreshControls();
        SetStatus("正在连接");
        try
        {
            if (!workspace.Configured)
                await Task.Run(() => workspace.Configure(url, path, id == "" ? "root" : id, onDemand, key));
            else if (key != "") await Task.Run(() => workspace.Reauthorize(key));
            token.Clear();
            if (closing) return;
            busy = false;
            running = new();
            RefreshControls();
            var progress = new Progress<string>(message => SetStatus(message));
            await Task.Run(() =>
            {
                using var engine = new SyncEngine(workspace, ((IProgress<string>)progress).Report, running.Token);
                engine.Noticed += OnNoticed;
                try { engine.Run(TimeSpan.FromSeconds(10)); }
                finally { engine.Noticed -= OnNoticed; }
            });
            SetStatus("同步已暂停");
        }
        catch (Exception) when (running?.IsCancellationRequested == true) { SetStatus("同步已暂停"); }
        catch (Exception e) { SetStatus(e.Message, true); }
        finally
        {
            running?.Dispose();
            running = null;
            busy = false;
            RefreshControls();
        }
    }

    private void RefreshControls()
    {
        bool bound = workspace.Configured;
        bool idle = !busy && running == null;
        browse.Enabled = demand.Enabled = root.Enabled = remote.Enabled = server.Enabled = !bound && idle;
        token.Enabled = idle;
        token.PlaceholderText = bound ? "留空沿用当前授权" : "mp_";
        start.Enabled = !busy;
        start.Text = running != null ? "暂停同步" : "开始同步";
        open.Visible = unlink.Visible = bound;
        unlink.Enabled = idle;
        if (closing && idle) BeginInvoke(Close);
    }

    private void SetStatus(string value, bool error = false)
    {
        status.ForeColor = error ? Red : Ink;
        status.Text = value;
    }

    private Label LabelAt(string label, int left, int top, int width, int height)
    {
        var item = new Label { Text = label, Left = left, Top = top, Width = width, Height = height, AutoEllipsis = true };
        Controls.Add(item);
        return item;
    }

    private TextBox Field(string label, string hint, int y, int width)
    {
        LabelAt(label, 28, y, width, 22);
        var panel = new Panel { Left = 28, Top = y + 22, Width = width, Height = 38, BackColor = Color.White };
        var box = new TextBox
        {
            AccessibleName = label, PlaceholderText = hint, Left = 10, Top = 9, Width = width - 20,
            BorderStyle = BorderStyle.None, ForeColor = Ink
        };
        panel.Paint += (_, e) =>
        {
            using var pen = new Pen(box.Focused ? Blue : Color.FromArgb(172, 216, 252), 0.5f);
            e.Graphics.DrawRectangle(pen, 0, 0, panel.Width - 1, panel.Height - 1);
        };
        box.GotFocus += (_, _) => panel.Invalidate();
        box.LostFocus += (_, _) => panel.Invalidate();
        panel.Controls.Add(box);
        Controls.Add(panel);
        return box;
    }

    private Button ActionAt(string text, int x, int y, int width, bool primary)
    {
        var button = new Button
        {
            Text = text, Left = x, Top = y, Width = width, Height = 38, FlatStyle = FlatStyle.Flat,
            ForeColor = primary ? Color.White : Ink, BackColor = primary ? Blue : Tint
        };
        button.FlatAppearance.BorderSize = 0;
        void Shape()
        {
            using var shape = new GraphicsPath();
            int d = button.Height;
            shape.AddArc(0, 0, d, d, 90, 180);
            shape.AddArc(button.Width - d, 0, d, d, 270, 180);
            shape.CloseFigure();
            button.Region = new Region(shape);
        }
        Shape();
        button.SizeChanged += (_, _) => Shape();
        Controls.Add(button);
        return button;
    }
}
