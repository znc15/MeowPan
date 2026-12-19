using MeowPan.Sync;
using System.Drawing.Imaging;

internal static class Program
{
    private static void Expect(bool ok, string message)
    {
        if (!ok) throw new InvalidOperationException(message);
    }

    private static void Reject<T>(Action action) where T : Exception
    {
        try { action(); }
        catch (T) { return; }
        throw new InvalidOperationException("Expected " + typeof(T).Name);
    }

    [STAThread]
    private static int Main(string[] args)
    {
        try
        {
            Application.SetHighDpiMode(HighDpiMode.SystemAware);
            Application.EnableVisualStyles();
            if (args is ["snapshot", var output])
            {
                using var ws = new Workspace(Path.Combine(Path.GetDirectoryName(output)!, "preview"));
                using var window = new SyncWindow(ws);
                window.StartPosition = FormStartPosition.Manual;
                window.Location = new Point(-30000, -30000);
                window.ShowInTaskbar = false;
                window.Show();
                Application.DoEvents();
                using var image = new Bitmap(window.Width, window.Height);
                window.DrawToBitmap(image, new Rectangle(Point.Empty, image.Size));
                image.Save(output, ImageFormat.Png);
                return 0;
            }
            Journey(args[0], args[1], Console.ReadLine()!, Console.ReadLine()!, Console.ReadLine()!);
            return 0;
        }
        catch (Exception e) { Console.Error.WriteLine(e); return 1; }
    }

    private static void Journey(string server, string temp, string token, string other, string readOnly)
    {
        string a = Path.Combine(temp, "device-a"), b = Path.Combine(temp, "device-b");
        string docA = Path.Combine(a, "设计", "notes.txt");
        string docB = Path.Combine(b, "设计", "notes.txt");
        using var wa = new Workspace(Path.Combine(temp, "state-a"));
        using var wb = new Workspace(Path.Combine(temp, "state-b"));
        Reject<UnauthorizedAccessException>(() => wa.Configure(server, a, "root", false, readOnly));
        wa.Configure(server, a, "root", false, token);
        Reject<UnauthorizedAccessException>(() => wa.Reauthorize(other));
        Expect(!File.ReadAllText(Path.Combine(temp, "state-a", "settings.json")).Contains(token), "exposed token");
        using var first = new SyncEngine(wa, Console.WriteLine);
        Directory.CreateDirectory(Path.GetDirectoryName(docA)!);
        File.WriteAllText(docA, "initial");
        var data = new byte[2 * 1024 * 1024 + 13];
        Random.Shared.NextBytes(data);
        File.WriteAllBytes(Path.Combine(a, "video.bin"), data);
        File.WriteAllBytes(Path.Combine(a, "empty"), []);
        first.Sync();

        wb.Configure(server, b, "root", true, token);
        try
        {
            using (var second = new SyncEngine(wb, Console.WriteLine))
            {
                second.Sync();
                string binary = Path.Combine(b, "video.bin");
                Expect(new FileInfo(binary).Length == data.Length && File.GetAttributes(binary).HasFlag(FileAttributes.Offline),
                    "initial file is not an offline placeholder");
                second.Sync();
                Expect(File.GetAttributes(binary).HasFlag(FileAttributes.Offline), "scan hydrated placeholder");
                string subdir = Path.Combine(b, "新建", "视频");
                Directory.CreateDirectory(subdir);
                string original = wb.LoadIndex().Synced["video.bin"].Node.Id;
                File.Move(binary, Path.Combine(subdir, "video.bin"));
                binary = Path.Combine(subdir, "video.bin");
                second.Sync();
                first.Sync();
                Expect(wa.LoadIndex().Synced[@"新建\视频\video.bin"].Node.Id == original &&
                    File.GetAttributes(binary).HasFlag(FileAttributes.Offline), "move into a new folder downloaded or replaced the file");
                Expect(File.ReadAllBytes(binary).SequenceEqual(data), "native recall changed bytes");
                Expect(new FileInfo(Path.Combine(b, "empty")).Length == 0, "empty file");
                second.Fetch(@"设计\notes.txt");
                Expect(File.ReadAllText(docB) == "initial", "explicit recall");
                File.WriteAllText(docB, "written on B");
                second.Sync();
                first.Sync();
                Expect(File.ReadAllText(docA) == "written on B", "B to A update");
                File.WriteAllText(docA, "cloud version");
                File.WriteAllText(docB, "local version");
                first.Sync();
                second.Sync();
                first.Sync();
                Expect(File.ReadAllText(docB) == "cloud version", "lost cloud edit");
                var copy = Directory.GetFiles(Path.GetDirectoryName(docA)!, "*冲突副本*").Single();
                Expect(File.ReadAllText(copy) == "local version", "lost conflicting edit");

                string moved = Path.Combine(b, "设计", "renamed.txt");
                var nodeId = wb.LoadIndex().Synced[@"设计\notes.txt"].Node.Id;
                File.Move(docB, moved);
                second.Sync();
                first.Sync();
                Expect(!File.Exists(docA) && wa.LoadIndex().Synced[@"设计\renamed.txt"].Node.Id == nodeId, "rename lost identity");
                Directory.Move(Path.Combine(a, "设计"), Path.Combine(a, "项目"));
                first.Sync();
                second.Sync();
                Expect(File.ReadAllText(Path.Combine(b, "项目", "renamed.txt")) == "cloud version", "directory move");

                Directory.Delete(Path.Combine(a, "项目"), true);
                first.Sync();
                second.Sync();
                Expect(!Directory.Exists(Path.Combine(b, "项目")), "delete did not propagate");
                var trashed = second.Trash().Single(n => n.DisplayName == "项目");
                second.Restore(trashed.Id);
                first.Sync();
                Expect(File.ReadAllText(Path.Combine(a, "项目", "renamed.txt")) == "cloud version", "restore failed");

                // The folder itself has not changed version. A new child must
                // still prevent a stale local delete from trashing the tree.
                Directory.Delete(Path.Combine(b, "项目"), true);
                File.WriteAllText(Path.Combine(a, "项目", "新文件.txt"), "keep");
                first.Sync();
                second.Sync();
                Expect(File.ReadAllText(Path.Combine(b, "项目", "新文件.txt")) == "keep", "offline delete won over remote edit");

                string edit = Path.Combine(b, "项目", "新文件.txt");
                File.WriteAllText(edit, "unsaved edits");
                File.Delete(Path.Combine(a, "项目", "新文件.txt"));
                first.Sync();
                second.Sync();
                first.Sync();
                Expect(!File.Exists(edit) &&
                    File.ReadAllText(Directory.GetFiles(Path.Combine(a, "项目"), "新文件*冲突副本*").Single()) == "unsaved edits",
                    "edit lost to remote deletion");
            }

            var stale = wb.LoadIndex();
            stale.Cursor = "expired";
            wb.Save(stale);
            using (var restarted = new SyncEngine(wb, Console.WriteLine))
            {
                restarted.Sync();
                Expect(wb.LoadIndex().Cursor != "expired", "cursor did not refresh");
                File.WriteAllText(Path.Combine(b, "local.txt"), "from B after reconnect");
            }
            Reconnect(server, wb);
            first.Sync();
            Expect(File.ReadAllText(Path.Combine(a, "local.txt")) == "from B after reconnect", "offline change lost");
            Directory.Move(a, a + "-away");
            Directory.CreateDirectory(a);
            Reject<IOException>(first.Sync);
            Directory.Delete(a);
            Directory.Move(a + "-away", a);
            wb.Unlink();
            Expect(File.ReadAllText(Path.Combine(b, "项目", "renamed.txt")) == "cloud version", "unlink lost a file");
            Console.WriteLine("Native recall, conflict copies, moves, restore and reconnect passed.");
        }
        finally
        {
            if (wb.Configured) WindowsFiles.Unregister(b);
        }
    }

    private static void Reconnect(string server, Workspace wb)
    {
        using var client = new HttpClient { BaseAddress = new Uri(server) };
        using var stop = new CancellationTokenSource(TimeSpan.FromSeconds(15));
        client.GetStringAsync("test/offline").GetAwaiter().GetResult();
        bool retried = false, completed = false;
        using var engine = new SyncEngine(wb, message =>
        {
            if (message.Contains("秒后重试"))
            {
                retried = true;
                client.GetStringAsync("test/online").GetAwaiter().GetResult();
            }
            if (message.StartsWith("已同步"))
            {
                completed = true;
                stop.Cancel();
            }
        }, stop.Token);
        engine.Run(TimeSpan.FromSeconds(1));
        Expect(retried && completed, "reconnect did not retry and finish");
    }
}
