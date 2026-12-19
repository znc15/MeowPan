using System.Text;
using System.Runtime.InteropServices;

namespace MeowPan.Sync;

internal static class Program
{
    [DllImport("kernel32.dll")]
    private static extern bool FreeConsole();

    [STAThread]
    private static int Main(string[] args)
    {
        if (args.Length == 0) FreeConsole();
        else Console.OutputEncoding = Encoding.UTF8;
        using var stop = new CancellationTokenSource();
        if (args.Length != 0) Console.CancelKeyPress += (_, e) => { e.Cancel = true; stop.Cancel(); };
        try
        {
            if (args.Length > 0 && args[0] is "help" or "--help" or "-h")
            {
                Console.WriteLine("""
                    MeowPan.Sync  Windows 双向同步
                      init <站点> <本地目录> [--remote 目录ID] [--on-demand]
                      run                    持续同步，Ctrl+C 退出
                      sync                   同步一次
                      fetch <相对路径>        将文件下载到本地
                      trash                  查看回收站
                      restore <项目ID>        恢复并同步
                      auth                   更新 API 令牌
                      status                 查看绑定
                      unlink                 下载占位文件后解除绑定
                    """);
                return 0;
            }
            using var workspace = new Workspace(Workspace.DefaultHome);
            if (args.Length == 0)
            {
                ApplicationConfiguration.Initialize();
                Application.Run(new SyncWindow(workspace));
                return 0;
            }
            switch (args)
            {
                case ["init", var server, var root, .. var options]:
                    string remote = "root";
                    bool demand = false;
                    for (int i = 0; i < options.Length; i++)
                    {
                        if (options[i] == "--on-demand") demand = true;
                        else if (options[i] == "--remote" && i + 1 < options.Length) remote = options[++i];
                        else throw Usage();
                    }
                    workspace.Configure(server, root, remote, demand, Token());
                    Console.WriteLine("已绑定，执行 run 开始同步");
                    break;
                case ["auth"]:
                    workspace.Reauthorize(Token());
                    Console.WriteLine("已更新授权");
                    break;
                case ["status"]:
                    var cfg = workspace.Load();
                    Console.WriteLine($"{cfg.Server} / {cfg.Remote} ↔ {cfg.Root}，{(cfg.OnDemand ? "按需下载" : "完整下载")}");
                    break;
                case ["unlink"]:
                    workspace.Unlink();
                    Console.WriteLine("已解除绑定，本地文件已保留");
                    break;
                default:
                    using (var engine = new SyncEngine(workspace, Console.WriteLine, stop.Token))
                    {
                        switch (args)
                        {
                            case ["run"]: engine.Run(TimeSpan.FromSeconds(10)); break;
                            case ["sync"]: engine.Sync(); Console.WriteLine("同步完成"); break;
                            case ["trash"]:
                                foreach (var n in engine.Trash()) Console.WriteLine($"{n.Id}  {n.DisplayName}");
                                break;
                            case ["restore", var id]: engine.Restore(id); break;
                            case ["fetch", var path]: engine.Sync(); engine.Fetch(path); break;
                            default: throw Usage();
                        }
                    }
                    break;
            }
            return 0;
        }
        catch (Exception) when (stop.IsCancellationRequested) { return 0; }
        catch (Exception e)
        {
            if (args.Length == 0) MessageBox.Show(e.Message, "MeowPan 同步", MessageBoxButtons.OK, MessageBoxIcon.Error);
            else Console.Error.WriteLine(e.Message);
            return 1;
        }
    }

    private static ArgumentException Usage() => new("参数无效，请执行 MeowPan.Sync --help");

    private static string Token()
    {
        if (Console.IsInputRedirected) return Console.ReadLine() ?? "";
        Console.Write("读写 API 令牌：");
        var token = new StringBuilder();
        while (true)
        {
            var key = Console.ReadKey(true);
            if (key.Key == ConsoleKey.Enter) { Console.WriteLine(); return token.ToString(); }
            if (key.Key == ConsoleKey.Backspace && token.Length > 0) token.Length--;
            else if (!char.IsControl(key.KeyChar)) token.Append(key.KeyChar);
        }
    }
}
