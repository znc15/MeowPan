using System.Text;

namespace MeowPan.Sync;

internal enum SyncNoticeKind { Summary, Conflict, Error }

internal sealed record SyncNotice(SyncNoticeKind Kind, string Message);

internal sealed class SyncEngine : IDisposable
{
    private static readonly StringComparer Names = StringComparer.OrdinalIgnoreCase;
    private static readonly TimeSpan ErrorNoticeInterval = TimeSpan.FromMinutes(5);
    private readonly Workspace workspace;
    private readonly Settings cfg;
    private readonly Index index;
    private readonly Drive api;
    private readonly WindowsFiles? provider;
    private readonly Action<string> report;
    private readonly CancellationToken stop;
    private Dictionary<string, Node> cloud = new(Names);
    private Dictionary<string, Stamp> local = new(Names);
    private Dictionary<string, Entry> Synced => index.Synced;
    private int uploaded, downloaded;
    private string lastError = "";
    private DateTime lastErrorAt = DateTime.MinValue;

    /// <summary>Raised for tray notifications, always off the UI thread.</summary>
    public event Action<SyncNotice>? Noticed;

    private void Notify(SyncNoticeKind kind, string message) =>
        Noticed?.Invoke(new SyncNotice(kind, message));

    /// <summary>Repeats one error at most once per interval so a flapping
    /// connection cannot fill the notification area.</summary>
    private void NotifyError(string message)
    {
        if (message == lastError && DateTime.UtcNow - lastErrorAt < ErrorNoticeInterval) return;
        lastError = message;
        lastErrorAt = DateTime.UtcNow;
        Notify(SyncNoticeKind.Error, message);
    }

    public SyncEngine(Workspace workspace, Action<string> report, CancellationToken stop = default)
    {
        this.workspace = workspace;
        this.report = report;
        this.stop = stop;
        cfg = workspace.Load();
        Workspace.VerifyRoot(cfg);
        index = workspace.LoadIndex();
        api = new(cfg.Server, cfg.Token(), stop);
        if (cfg.OnDemand) provider = new(cfg.Root, api);
    }

    public void Dispose()
    {
        provider?.Dispose();
        api.Dispose();
    }

    public Node[] Trash() => api.Trash();
    public void Restore(string id)
    {
        api.Restore(id);
        Sync();
    }

    public void Fetch(string relative)
    {
        string key = Path.GetRelativePath(cfg.Root, Path.GetFullPath(relative, cfg.Root));
        if (!Synced.TryGetValue(key, out var entry) || entry.Node.Folder)
            throw new ArgumentException("请指定已同步的文件");
        WindowsFiles.Fetch(Full(key));
    }

    public void Run(TimeSpan interval)
    {
        var delay = TimeSpan.FromSeconds(2);
        while (!stop.IsCancellationRequested)
        {
            try
            {
                Sync();
                report($"已同步 {Synced.Count} 项，{DateTime.Now:HH:mm:ss}");
                delay = TimeSpan.FromSeconds(2);
                stop.WaitHandle.WaitOne(interval);
            }
            catch (DriveException e) when (e.Status == System.Net.HttpStatusCode.Unauthorized)
            {
                NotifyError("授权已失效，请重新绑定令牌");
                throw new UnauthorizedAccessException("授权已失效，请重新绑定令牌", e);
            }
            catch (Exception e) when (!stop.IsCancellationRequested &&
                e is IOException or HttpRequestException or OperationCanceledException)
            {
                report($"{e.Message}，{delay.TotalSeconds:0} 秒后重试");
                NotifyError(e.Message);
                stop.WaitHandle.WaitOne(delay);
                delay = TimeSpan.FromSeconds(Math.Min(60, delay.TotalSeconds * 2));
            }
        }
    }

    public void Sync()
    {
        uploaded = downloaded = 0;
        Workspace.VerifyRoot(cfg);
        bool changed = ReadChanges();
        cloud = Paths(index.Remote, cfg.Remote);
        local = Scan(cfg.Root);
        Workspace.VerifyRoot(cfg);
        if (!changed && local.Count == Synced.Count && local.Count == cloud.Count &&
            local.All(p => Synced.TryGetValue(p.Key, out var entry) && entry.Stamp == p.Value &&
                cloud.TryGetValue(p.Key, out var n) && n == entry.Node && Path.GetFileName(p.Key) == n.DisplayName))
            return;
        try
        {
            ApplyMoves();
            RemoveMissingRemote();
            RemoveMissingLocal();
            foreach (var (key, node) in cloud.OrderBy(pair => pair.Key.Length).ToArray())
            {
                stop.ThrowIfCancellationRequested();
                Merge(key, node);
            }
            // Also picks up conflict siblings and any new local directories.
            foreach (var (key, stamp) in Scan(cfg.Root).OrderBy(pair => pair.Key.Length))
            {
                stop.ThrowIfCancellationRequested();
                if (cloud.ContainsKey(key)) continue;
                string parent = ParentId(key);
                Node created = stamp.Folder ? api.MakeFolder(parent, Path.GetFileName(key)) :
                    api.Upload(Full(key), parent, null);
                Track(key, created, stamp);
                if (!stamp.Folder) uploaded++;
                report("上传 " + key);
            }
        }
        finally
        {
            // Keep completed writes on a later transfer failure. An untouched
            // base is reconciled against the same remote revision on retry.
            workspace.Save(index);
        }
        Summarize();
    }

    /// <summary>Emits one batched notice per pass so a bulk upload does not
    /// raise a notification for every file.</summary>
    private void Summarize()
    {
        if (uploaded == 0 && downloaded == 0) return;
        var parts = new List<string>(2);
        if (uploaded > 0) parts.Add($"上传 {uploaded} 个");
        if (downloaded > 0) parts.Add($"下载 {downloaded} 个");
        Notify(SyncNoticeKind.Summary, "同步完成：" + string.Join("，", parts));
        uploaded = downloaded = 0;
    }

    private bool ReadChanges()
    {
        string cursor = index.Cursor;
        bool changed = cursor == "";
        var remote = new Dictionary<string, Node>(index.Remote);
        while (true)
        {
            Page page;
            try { page = api.Changes(cursor); }
            catch (DriveException e) when (cursor != "" && e.Code == "CURSOR_EXPIRED")
            {
                remote.Clear();
                cursor = "";
                changed = true;
                continue;
            }
            if (page.UserId != cfg.User || !page.Writable) throw new UnauthorizedAccessException("同步账号或权限已变化");
            changed |= page.Items.Length != 0;
            foreach (var node in page.Items)
            {
                if (node.Removed) remote.Remove(node.Id);
                else remote[node.Id] = node;
            }
            cursor = page.Cursor;
            if (!page.HasMore) break;
        }
        index.Remote = remote;
        index.Cursor = cursor;
        return changed;
    }

    internal static Dictionary<string, Node> Paths(Dictionary<string, Node> nodes, string root)
    {
        if (root != "root" && (!nodes.TryGetValue(root, out var folder) || !folder.Folder))
            throw new IOException("云端同步目录已移除，请从回收站恢复");
        var paths = new Dictionary<string, Node>(Names);
        var children = nodes.Values.ToLookup(n => n.ParentId);
        var pending = new Queue<(string Id, string Path)>();
        pending.Enqueue((root, ""));
        while (pending.TryDequeue(out var parent))
        {
            foreach (var node in children[parent.Id])
            {
                ValidateName(node.DisplayName);
                var path = Path.Combine(parent.Path, node.DisplayName);
                if (!paths.TryAdd(path, node))
                    throw new IOException("Windows 下存在同名项目，请在网盘重命名：" + path);
                if (node.Folder) pending.Enqueue((node.Id, path));
            }
        }
        return paths;
    }

    private static void ValidateName(string name)
    {
        string device = name.Split('.')[0].TrimEnd().ToUpperInvariant();
        if (string.IsNullOrWhiteSpace(name) || IsStaging(name) || name != name.Trim() || name.EndsWith('.') ||
            name.IndexOfAny(Path.GetInvalidFileNameChars()) != -1 ||
            device is "CON" or "AUX" or "PRN" or "NUL" ||
            device.Length == 4 && device[3] is >= '1' and <= '9' && device[..3] is "COM" or "LPT")
            throw new IOException("请重命名 Windows 无法同步的项目：" + name);
    }

    internal static Dictionary<string, Stamp> Scan(string root)
    {
        var files = new Dictionary<string, Stamp>(Names);
        var pending = new Stack<string>();
        pending.Push(root);
        while (pending.TryPop(out var dir))
        {
            foreach (string path in Directory.EnumerateFileSystemEntries(dir))
            {
                var name = Path.GetFileName(path);
                if (IsStaging(name)) continue;
                ValidateName(name);
                string relative = Path.GetRelativePath(root, path);
                var stamp = WindowsFiles.Inspect(path);
                files.Add(relative, stamp);
                if (stamp.Folder) pending.Push(path);
            }
        }
        return files;
    }

    private static bool IsStaging(string name) => name.StartsWith(".meowpan-", StringComparison.Ordinal) &&
        name.EndsWith(".tmp", StringComparison.Ordinal) && name.Length == 45 && Guid.TryParseExact(name[9..^4], "N", out _);

    private string Full(string key) => Path.Combine(cfg.Root, key);
    private string ParentId(string key)
    {
        var parent = Path.GetDirectoryName(key);
        if (string.IsNullOrEmpty(parent)) return cfg.Remote;
        if (cloud.TryGetValue(parent, out var node)) return node.Id;
        // A user can move an offline placeholder into a brand-new directory.
        // Create its parents first so the move retains the original object.
        var stamp = WindowsFiles.Inspect(Full(parent));
        var folder = api.MakeFolder(ParentId(parent), Path.GetFileName(parent));
        Track(parent, folder, stamp);
        return folder.Id;
    }

    private void Track(string key, Node node, Stamp stamp)
    {
        index.Remote[node.Id] = cloud[key] = node;
        Synced[key] = new(node, stamp);
    }

    private static bool Under(string path, string prefix) =>
        Names.Equals(path, prefix) || path.StartsWith(prefix + Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase);

    private static void Relocate<T>(Dictionary<string, T> map, string from, string to)
    {
        foreach (var pair in map.Where(x => Under(x.Key, from)).ToArray())
        {
            map.Remove(pair.Key);
            map.Add(to + pair.Key[from.Length..], pair.Value);
        }
    }

    private void ApplyMoves()
    {
        var destinations = cloud.ToDictionary(e => e.Value.Id, e => e.Key);
        var localMoves = local.GroupBy(e => e.Value.FileId).Where(g => g.Count() == 1)
            .ToDictionary(g => g.Key, g => g.Single().Key);
        foreach (string from in Synced.Keys.OrderBy(k => k.Length).ToArray())
        {
            if (!Synced.TryGetValue(from, out var entry) || !destinations.TryGetValue(entry.Node.Id, out string? target)) continue;
            var node = cloud[target];
            bool exists = local.ContainsKey(from);
            if (from != target && exists)
            {
                if (!Names.Equals(from, target) && local.ContainsKey(target)) continue;
                Directory.CreateDirectory(Path.GetDirectoryName(Full(target))!);
                MoveLocal(from, target, entry.Node.Folder);
                Relocate(local, from, target);
                Relocate(Synced, from, target);
                report($"云端移动 {from} → {target}");
            }
            else if (from == target && localMoves.TryGetValue(entry.Stamp.FileId, out var to) &&
                from != to && (!exists || Names.Equals(from, to)) && !node.Locked &&
                (Names.Equals(from, to) || !cloud.ContainsKey(to)))
            {
                var moved = api.Move(node, ParentId(to), Path.GetFileName(to));
                Relocate(cloud, from, to);
                Relocate(Synced, from, to);
                index.Remote[node.Id] = cloud[to] = moved;
                report($"本地移动 {from} → {to}");
            }
        }
    }

    private void MoveLocal(string from, string to, bool folder)
    {
        if (folder) Directory.Move(Full(from), Full(to));
        else File.Move(Full(from), Full(to));
    }

    private void RemoveMissingRemote()
    {
        foreach (var (key, entry) in Synced.OrderByDescending(p => p.Key.Length).ToArray())
        {
            if (cloud.TryGetValue(key, out var node) && node.Id == entry.Node.Id) continue;
            if (local.TryGetValue(key, out var current))
            {
                if (entry.Stamp != current)
                    Conflict(key, current);
                else if (current.Folder)
                {
                    if (!Directory.EnumerateFileSystemEntries(Full(key)).Any())
                    {
                        Directory.Delete(Full(key));
                        local.Remove(key);
                    }
                }
                else
                {
                    EnsureUnchanged(key, current);
                    File.Delete(Full(key));
                    local.Remove(key);
                }
            }
            Synced.Remove(key);
            report("云端移除 " + key);
        }
    }

    private void RemoveMissingLocal()
    {
        var protectedFolders = Synced.Where(p => p.Value.Node.Folder &&
            local.TryGetValue(p.Key, out var current) && !current.Folder).Select(p => p.Key).ToHashSet(Names);
        foreach (var (key, entry) in Synced.OrderBy(p => p.Key.Length).ToArray())
        {
            if (!Synced.ContainsKey(key) || local.ContainsKey(key) || protectedFolders.Any(p => Under(key, p))) continue;
            var tree = entry.Node.Folder ? cloud.Where(p => Under(p.Key, key)).ToArray() : [new(key, cloud[key])];
            if (tree.Any(p => p.Value.Locked || !Synced.TryGetValue(p.Key, out var old) || old.Node.Version != p.Value.Version))
            {
                if (entry.Node.Folder) protectedFolders.Add(key);
                report("保留云端变更 " + key);
                continue;
            }
            api.Remove(entry.Node, index.Cursor);
            foreach (var (path, node) in tree)
            {
                index.Remote.Remove(node.Id);
                cloud.Remove(path);
                Synced.Remove(path);
            }
            report("移入回收站 " + key);
        }
    }

    private void Merge(string key, Node node)
    {
        local.TryGetValue(key, out var current);
        Synced.TryGetValue(key, out var previous);
        if (current != null && current.Folder != node.Folder)
        {
            Conflict(key, current);
            current = null;
        }
        if (node.Folder)
        {
            Directory.CreateDirectory(Full(key));
            Track(key, node, WindowsFiles.Inspect(Full(key)));
            return;
        }
        if (current != null)
        {
            bool remoteEdit = previous?.Node.ContentId != node.ContentId;
            bool localEdit = previous?.Stamp != current;
            if (!localEdit && !remoteEdit)
            {
                Track(key, node, current);
                return;
            }
            if (localEdit)
            {
                if (!remoteEdit && !node.Locked)
                {
                    var saved = api.Upload(Full(key), node.ParentId, node);
                    Track(key, saved, current);
                    uploaded++;
                    report("更新云端 " + key);
                    return;
                }
                if (current.Size == node.SizeBytes && SameContent(key, node))
                {
                    Track(key, node, current);
                    return;
                }
                Conflict(key, current);
                current = null;
            }
        }
        Place(key, node, current);
    }

    private bool SameContent(string key, Node node)
    {
        using var file = File.OpenRead(Full(key));
        byte[] compare = new byte[1024 * 1024];
        bool equal = true;
        api.Download(node.Id, node.ContentId!, node.SizeBytes, (buffer, count, _) =>
        {
            file.ReadExactly(compare, 0, count);
            equal &= buffer.AsSpan(0, count).SequenceEqual(compare.AsSpan(0, count));
        });
        return equal;
    }

    private void Place(string key, Node node, Stamp? current)
    {
        string path = Full(key);
        string temp = Path.Combine(Path.GetDirectoryName(path)!, $".meowpan-{Guid.NewGuid():N}.tmp");
        bool placeholder = cfg.OnDemand && node.SizeBytes > 0;
        try
        {
            if (placeholder) WindowsFiles.Create(temp, node);
            else
            {
                using (var file = File.Create(temp))
                    api.Download(node.Id, node.ContentId!, node.SizeBytes, (buf, count, _) => file.Write(buf, 0, count));
                File.SetLastWriteTimeUtc(temp, node.UpdatedAt);
            }
            if (current != null) EnsureUnchanged(key, current);
            File.Move(temp, path, current != null);
            Track(key, node, WindowsFiles.Inspect(path));
            if (!placeholder) downloaded++;
            report((placeholder ? "按需同步 " : "下载 ") + key);
        }
        finally { File.Delete(temp); }
    }

    private void EnsureUnchanged(string key, Stamp expected)
    {
        if (WindowsFiles.Inspect(Full(key)) != expected)
            throw new IOException("文件正在修改：" + key);
    }

    private void Conflict(string key, Stamp current)
    {
        string ext = current.Folder ? "" : Path.GetExtension(key);
        string stem = Path.GetFileName(key)[..^ext.Length];
        string copy;
        int n = 0;
        do
        {
            var suffix = $" (冲突副本 {DateTime.Now:yyyyMMdd-HHmmss}{(n == 0 ? "" : "-" + n)})" + ext;
            while (stem.Length > 0 && Encoding.UTF8.GetByteCount(stem + suffix) > 255)
                stem = stem[..^1];
            copy = Path.Combine(Path.GetDirectoryName(key)!, stem + suffix);
            n++;
        } while (cloud.ContainsKey(copy) || Path.Exists(Full(copy)));
        MoveLocal(key, copy, current.Folder);
        Relocate(local, key, copy);
        Synced.Remove(key);
        report("保存冲突副本 " + copy);
        Notify(SyncNoticeKind.Conflict, "检测到文件冲突，已保存副本：" + copy);
    }
}
