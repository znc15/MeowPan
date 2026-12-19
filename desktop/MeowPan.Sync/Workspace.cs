using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace MeowPan.Sync;

internal record Settings(string Server, string Root, string Remote, string User, ulong RootId, bool OnDemand, byte[] Credential)
{
    public string Token() => Encoding.UTF8.GetString(ProtectedData.Unprotect(Credential, null, DataProtectionScope.CurrentUser));
}

internal record Stamp(ulong FileId, long Modified, long Size, bool Folder);
internal record Entry(Node Node, Stamp Stamp);
internal class Index
{
    public string Cursor { get; set; } = "";
    public Dictionary<string, Node> Remote { get; set; } = new();
    public Dictionary<string, Entry> Synced { get; set; } = new(StringComparer.OrdinalIgnoreCase);
}

internal sealed class Workspace : IDisposable
{
    public static string DefaultHome => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
        "MeowPan", "Sync");
    private readonly string home;
    private readonly FileStream lease;
    public bool Configured => File.Exists(Path.Combine(home, "settings.json"));

    public Workspace(string home)
    {
        this.home = Directory.CreateDirectory(home).FullName;
        try { lease = File.Open(Path.Combine(this.home, "sync.lock"), FileMode.OpenOrCreate, FileAccess.Write, FileShare.None); }
        catch (IOException e) { throw new IOException("同步已在运行，请先退出客户端", e); }
    }

    public Settings Configure(string server, string root, string remote, bool demand, string token)
    {
        if (Configured) throw new InvalidOperationException("已有同步目录，切换前请先解除绑定");
        using var api = new Drive(server, token);
        var page = Authorize(api);
        if (string.IsNullOrWhiteSpace(root)) throw new ArgumentException("请选择本地文件夹");
        root = Path.TrimEndingDirectorySeparator(Path.GetFullPath(root));
        if (Path.GetPathRoot(root) == root || Within(home, root) || Within(root, home))
            throw new ArgumentException("请选择独立的本地文件夹");
        if (remote != "root")
        {
            while (!page.Items.Any(n => n.Id == remote && n.Folder && !n.Removed))
            {
                if (!page.HasMore) throw new ArgumentException("找不到云端文件夹");
                page = api.Changes(page.Cursor);
            }
        }
        Directory.CreateDirectory(root);
        var settings = new Settings(server, root, remote, page.UserId, WindowsFiles.Inspect(root).FileId, demand, Protect(token));
        if (demand) WindowsFiles.Register(root);
        try
        {
            Save(new Index());
            Write("settings.json", settings);
        }
        catch
        {
            if (demand) WindowsFiles.Unregister(root);
            throw;
        }
        return settings;
    }

    private static byte[] Protect(string token) =>
        ProtectedData.Protect(Encoding.UTF8.GetBytes(token.Trim()), null, DataProtectionScope.CurrentUser);

    private static bool Within(string value, string root) =>
        (value + Path.DirectorySeparatorChar).StartsWith(root + Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase);

    private static Page Authorize(Drive api)
    {
        var p = api.Changes("");
        if (!p.Writable) throw new UnauthorizedAccessException("双向同步需要读写权限的 API 令牌");
        return p;
    }

    public void Reauthorize(string token)
    {
        var cfg = Load();
        using var api = new Drive(cfg.Server, token);
        if (Authorize(api).UserId != cfg.User) throw new UnauthorizedAccessException("请使用原账号的令牌");
        Write("settings.json", cfg with { Credential = Protect(token) });
    }

    public Settings Load() => Configured ? Read<Settings>("settings.json") : throw new InvalidOperationException("请先配置同步目录");
    public Index LoadIndex()
    {
        var state = Read<Index>("index.json");
        state.Synced = new(state.Synced, StringComparer.OrdinalIgnoreCase);
        return state;
    }
    public void Save(Index state) => Write("index.json", state);

    public void Unlink()
    {
        var cfg = Load();
        if (cfg.OnDemand)
        {
            VerifyRoot(cfg);
            using (var api = new Drive(cfg.Server, cfg.Token()))
            using (var provider = new WindowsFiles(cfg.Root, api))
            {
                foreach (var path in SyncEngine.Scan(cfg.Root).Where(x => !x.Value.Folder))
                    WindowsFiles.Fetch(Path.Combine(cfg.Root, path.Key));
            }
            WindowsFiles.Unregister(cfg.Root);
        }
        File.Delete(Path.Combine(home, "settings.json"));
        File.Delete(Path.Combine(home, "index.json"));
    }

    public static void VerifyRoot(Settings cfg)
    {
        if (!Directory.Exists(cfg.Root) || WindowsFiles.Inspect(cfg.Root).FileId != cfg.RootId)
            throw new IOException("原同步目录已断开或被替换，请恢复目录后重试");
    }

    private T Read<T>(string name)
    {
        using var file = File.OpenRead(Path.Combine(home, name));
        return JsonSerializer.Deserialize<T>(file) ?? throw new InvalidDataException("同步配置读取失败");
    }

    private void Write<T>(string name, T value)
    {
        string path = Path.Combine(home, name);
        using (var f = File.Create(path + ".tmp"))
        {
            JsonSerializer.Serialize(f, value);
            f.Flush(true);
        }
        File.Move(path + ".tmp", path, true);
    }

    public void Dispose() => lease.Dispose();
}
