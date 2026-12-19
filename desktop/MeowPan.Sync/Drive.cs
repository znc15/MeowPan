using System.Net;
using System.Net.Http.Headers;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace MeowPan.Sync;

internal record Node(string Id, string ParentId, string DisplayName, string Kind, int Version,
    long SizeBytes, string? ContentId, DateTime UpdatedAt, bool Locked, bool Removed)
{
    [JsonIgnore] public bool Folder => Kind == "folder";
}

internal record Page(string UserId, bool Writable, Node[] Items, bool HasMore, string Cursor);
internal record ApiError(string Code, string Message);
internal class DriveException(HttpStatusCode status, ApiError error) : IOException(error.Message)
{
    public string Code => error.Code;
    public HttpStatusCode Status => status;
}

internal sealed class Drive : IDisposable
{
    private record Envelope<T>(T Data, ApiError? Error);
    private static readonly JsonSerializerOptions Json = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        NumberHandling = JsonNumberHandling.AllowReadingFromString
    };
    private readonly HttpClient http;
    private readonly CancellationToken stop;

    public Drive(string server, string token, CancellationToken stop = default)
    {
        var uri = new Uri(server.TrimEnd('/') + "/api/v1/", UriKind.Absolute);
        if (!(uri.Scheme == "https" || uri.Scheme == "http" && uri.IsLoopback) ||
            uri.UserInfo != "" || uri.Query != "" || uri.Fragment != "")
            throw new ArgumentException("请使用 HTTPS 站点地址或本机回环地址");
        token = token.Trim();
        if (!token.StartsWith("mp_", StringComparison.Ordinal) || token.Any(char.IsWhiteSpace))
            throw new ArgumentException("请输入完整的 API 令牌");
        http = new(new SocketsHttpHandler { AllowAutoRedirect = false, ConnectTimeout = TimeSpan.FromSeconds(10) })
        {
            BaseAddress = uri,
            Timeout = TimeSpan.FromMinutes(30)
        };
        http.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue("Bearer", token);
        this.stop = stop;
    }

    private static string Q(string value) => Uri.EscapeDataString(value);

    private HttpResponseMessage Send(HttpMethod method, string url, HttpContent? content = null, int? version = null)
    {
        using var req = new HttpRequestMessage(method, url) { Content = content };
        if (version.HasValue) req.Headers.IfMatch.Add(new EntityTagHeaderValue($"\"{version.Value}\""));
        using var deadline = CancellationTokenSource.CreateLinkedTokenSource(stop);
        if (content is not StreamContent) deadline.CancelAfter(TimeSpan.FromSeconds(30));
        var response = http.Send(req, HttpCompletionOption.ResponseHeadersRead, deadline.Token);
        if (response.IsSuccessStatusCode) return response;
        using (response)
        {
            ApiError? error = null;
            try { error = JsonSerializer.Deserialize<Envelope<object>>(response.Content.ReadAsStream(stop), Json)?.Error; }
            catch (JsonException) { }
            throw new DriveException(response.StatusCode, error ?? new("", $"服务器返回 HTTP {(int)response.StatusCode}"));
        }
    }

    private T Call<T>(HttpMethod method, string url, HttpContent? content = null, int? version = null)
    {
        using var response = Send(method, url, content, version);
        var data = JsonSerializer.Deserialize<Envelope<T>>(response.Content.ReadAsStream(stop), Json);
        return data is { Data: not null } ? data.Data : throw new InvalidDataException("网盘响应缺少数据");
    }

    private static HttpContent Body(object body) =>
        new StringContent(JsonSerializer.Serialize(body, Json), System.Text.Encoding.UTF8, "application/json");

    public Page Changes(string cursor) => Call<Page>(HttpMethod.Get, "sync/changes?cursor=" + Q(cursor));
    public Node MakeFolder(string parent, string name) =>
        Call<Node>(HttpMethod.Post, "folders", Body(new { parent_id = parent, name }));
    public Node Move(Node node, string parent, string name) =>
        Call<Node>(HttpMethod.Patch, "files/" + Q(node.Id),
            Body(new { parent_id = parent, display_name = name }), node.Version) with { ContentId = node.ContentId };
    public Node[] Trash() => Call<Node[]>(HttpMethod.Get, "trash");
    public void Restore(string id) =>
        Call<Node>(HttpMethod.Post, "trash/" + Q(id) + "/restore", Body(new { auto_rename = true, fallback_root = true }));
    public void Remove(Node node, string cursor) =>
        Send(HttpMethod.Delete, "sync/files/" + Q(node.Id) + "?cursor=" + Q(cursor), version: node.Version).Dispose();

    public Node Upload(string path, string parent, Node? existing)
    {
        var name = Path.GetFileName(path);
        using var file = File.Open(path, FileMode.Open, FileAccess.Read, FileShare.Read);
        using var body = new StreamContent(file);
        body.Headers.ContentType = new("application/octet-stream");
        return existing is null
            ? Call<Node>(HttpMethod.Post, "sync/files?parent_id=" + Q(parent) + "&display_name=" + Q(name), body)
            : Call<Node>(HttpMethod.Put, "sync/files/" + Q(existing.Id), body, existing.Version);
    }

    public void Download(string id, string contentId, long size, Action<byte[], int, long> write)
    {
        using var res = Send(HttpMethod.Get, "sync/files/" + Q(id) + "?content_id=" + Q(contentId));
        if (res.Content.Headers.ContentLength is long length && length != size)
            throw new InvalidDataException("文件长度已变更");
        using var stream = res.Content.ReadAsStream(stop);
        using var idle = CancellationTokenSource.CreateLinkedTokenSource(stop);
        var buffer = new byte[Math.Min(size, 1024 * 1024)];
        for (long offset = 0; offset < size;)
        {
            int count = (int)Math.Min(buffer.Length, size - offset);
            int received = 0;
            while (received < count)
            {
                idle.CancelAfter(TimeSpan.FromSeconds(45));
                int n = stream.ReadAsync(buffer, received, count - received, idle.Token).GetAwaiter().GetResult();
                if (n == 0) throw new EndOfStreamException("文件传输中断");
                received += n;
            }
            idle.CancelAfter(Timeout.Infinite);
            write(buffer, count, offset);
            offset += count;
        }
    }

    public void Dispose() => http.Dispose();
}
