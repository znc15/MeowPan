using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;

namespace MeowPan.Sync;

// Windows Cloud Files (cfapi.h). Only file contents are lazy: directory
// enumeration always comes from the complete, locally reconciled namespace.
internal sealed unsafe class WindowsFiles : IDisposable
{
    private const string Cloud = "cldapi.dll";
    private const uint OpenReparsePoint = 0x00200000, BackupSemantics = 0x02000000;
    private const int FetchData = 0, TransferData = 0, CallbackEnd = -1;
    private const int CloudFailure = unchecked((int)0xC000CF12);
    private readonly long key;
    private readonly GCHandle owner;

    public WindowsFiles(string root, Drive api)
    {
        var callbacks = stackalloc Callback[2];
        callbacks[0] = new() { Type = FetchData, Function = &Recall };
        callbacks[1] = new() { Type = CallbackEnd };
        owner = GCHandle.Alloc(api);
        int hr = CfConnectSyncRoot(root, callbacks, GCHandle.ToIntPtr(owner), 0, out key);
        if (hr < 0) owner.Free();
        Check(hr);
    }

    public void Dispose()
    {
        Check(CfDisconnectSyncRoot(key));
        owner.Free();
    }

    public static void Register(string root)
    {
        fixed (char* name = "MeowPan", version = "1.0")
        {
            var reg = new Registration
            {
                Size = sizeof(Registration), Provider = name, Version = version,
                ProviderId = new("27ec8ae4-0d09-47db-8d5c-9c70ee379bb3")
            };
            const int full = 2, alwaysFull = 3, disableOnDemandPopulation = 2;
            var policies = new Policies { Size = sizeof(Policies), Hydration = full, Population = alwaysFull };
            Check(CfRegisterSyncRoot(root, &reg, &policies, disableOnDemandPopulation));
        }
    }

    public static void Unregister(string root) => Check(CfUnregisterSyncRoot(root));

    public static void Create(string path, Node node)
    {
        var timestamp = node.UpdatedAt.ToUniversalTime().ToFileTimeUtc();
        var identity = Encoding.UTF8.GetBytes(node.Id + "\n" + node.ContentId);
        fixed (char* name = Path.GetFileName(path))
        fixed (byte* id = identity)
        {
            const int markInSync = 2;
            var info = new Placeholder
            {
                Name = name, Identity = id, IdentityLength = identity.Length,
                Creation = timestamp, Access = timestamp, Write = timestamp, Change = timestamp,
                Attributes = (int)FileAttributes.Normal, Size = node.SizeBytes, Flags = markInSync
            };
            Check(CfCreatePlaceholders(Path.GetDirectoryName(path)!, &info, 1, 0, out _));
            Check(info.Result);
        }
    }

    public static void Fetch(string path)
    {
        if ((File.GetAttributes(path) & FileAttributes.Offline) == 0) return;
        using var file = File.OpenHandle(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
        Check(CfHydratePlaceholder(file, 0, -1, 0, 0));
    }

    // FILE_FLAG_OPEN_REPARSE_POINT keeps metadata scans from recalling data.
    public static Stamp Inspect(string path)
    {
        using var file = CreateFileW(path, 0, 7, 0, 3, BackupSemantics | OpenReparsePoint, 0);
        if (file.IsInvalid || !GetFileInformationByHandle(file, out var info))
            throw new IOException(path + ": " + new Win32Exception(Marshal.GetLastWin32Error()).Message);
        if ((info.Attributes & FileAttributes.ReparsePoint) != 0)
        {
            if (!GetFileInformationByHandleEx(file, 9, out var tag, sizeof(AttributeTag)))
                throw new Win32Exception(Marshal.GetLastWin32Error());
            if ((tag.Tag & 0xffff0fff) != 0x9000001a)
                throw new IOException("请将链接或其他同步服务的目录移出同步范围：" + path);
        }
        bool folder = (info.Attributes & FileAttributes.Directory) != 0;
        return new(((ulong)info.IdHigh << 32) | info.IdLow,
            folder ? 0 : ((long)info.WriteHigh << 32) | info.WriteLow,
            folder ? 0 : ((long)info.SizeHigh << 32) | info.SizeLow, folder);
    }

    [UnmanagedCallersOnly]
    private static void Recall(CallbackInfo* info, FetchParameters* parameters)
    {
        var operation = new Operation
        {
            Size = sizeof(Operation), Type = TransferData, Connection = info->Connection,
            Transfer = info->Transfer, Request = info->Request
        };
        try
        {
            string[] pair = Encoding.UTF8.GetString(info->Identity, info->IdentityLength).Split('\n');
            var api = (Drive)GCHandle.FromIntPtr(info->Context).Target!;
            api.Download(pair[0], pair[1], info->SizeBytes, (buffer, count, offset) =>
            {
                fixed (byte* data = buffer)
                {
                    var transfer = new Transfer
                    {
                        Size = sizeof(Transfer), Offset = offset, Length = count, Buffer = data
                    };
                    Check(CfExecute(in operation, &transfer));
                }
            });
        }
        catch (Exception)
        {
            // Never unwind through a native callback. Fail the pending read;
            // Windows can request it again after the provider reconnects.
            var failure = new Transfer
            {
                Size = sizeof(Transfer), Status = CloudFailure,
                Offset = parameters->Offset, Length = parameters->Length
            };
            CfExecute(in operation, &failure);
        }
    }

    private static void Check(int hr)
    {
        if (hr < 0) throw new IOException($"Windows 云文件服务 0x{hr:X8}：{Marshal.GetExceptionForHR(hr)?.Message}", hr);
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct Registration
    {
        public int Size;
        public char* Provider, Version;
        public nint RootIdentity;
        public int RootLength;
        public nint FileIdentity;
        public int FileLength;
        public Guid ProviderId;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct Policies { public int Size, Hydration, Population, InSync, HardLink, Management; }

    [StructLayout(LayoutKind.Sequential)]
    private struct Callback
    {
        public int Type;
        public delegate* unmanaged<CallbackInfo*, FetchParameters*, void> Function;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct CallbackInfo
    {
        public int Size;
        public long Connection;
        public nint Context, VolumeGuid, VolumeName;
        public int Serial;
        public long RootId;
        public nint RootIdentity;
        public int RootLength;
        public long FileId, SizeBytes;
        public byte* Identity;
        public int IdentityLength;
        public nint NormalizedPath;
        public long Transfer;
        public byte Priority;
        public nint CorrelationVector, Process;
        public long Request;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct FetchParameters { public int Size, Padding, Flags; public long Offset, Length; }

    [StructLayout(LayoutKind.Sequential)]
    private struct Operation
    {
        public int Size, Type;
        public long Connection, Transfer;
        public nint CorrelationVector, SyncStatus;
        public long Request;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct Transfer
    {
        public int Size, Padding, Flags, Status;
        public byte* Buffer;
        public long Offset, Length;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct Placeholder
    {
        public char* Name;
        public long Creation, Access, Write, Change;
        public int Attributes;
        public long Size;
        public byte* Identity;
        public int IdentityLength, Flags, Result;
        public long Usn;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct FileInfoNative
    {
        public FileAttributes Attributes;
        public uint CreationLow, CreationHigh, AccessLow, AccessHigh, WriteLow, WriteHigh;
        public uint Volume, SizeHigh, SizeLow, Links, IdHigh, IdLow;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct AttributeTag { public uint Attributes, Tag; }

    [DllImport(Cloud, CharSet = CharSet.Unicode, ExactSpelling = true)]
    private static extern int CfRegisterSyncRoot(string root, Registration* registration, Policies* policies, int flags);
    [DllImport(Cloud, CharSet = CharSet.Unicode, ExactSpelling = true)]
    private static extern int CfUnregisterSyncRoot(string root);
    [DllImport(Cloud, CharSet = CharSet.Unicode, ExactSpelling = true)]
    private static extern int CfConnectSyncRoot(string root, Callback* callbacks, nint context, int flags, out long key);
    [DllImport(Cloud)]
    private static extern int CfDisconnectSyncRoot(long key);
    [DllImport(Cloud, CharSet = CharSet.Unicode, ExactSpelling = true)]
    private static extern int CfCreatePlaceholders(string parent, Placeholder* info, int count, int flags, out int processed);
    [DllImport(Cloud)]
    private static extern int CfExecute(in Operation operation, Transfer* parameters);
    [DllImport(Cloud)]
    private static extern int CfHydratePlaceholder(SafeFileHandle file, long offset, long length, int flags, nint overlapped);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, SetLastError = true)]
    private static extern SafeFileHandle CreateFileW(string path, uint access, uint share, nint security, int disposition, uint flags, nint template);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GetFileInformationByHandle(SafeFileHandle file, out FileInfoNative info);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool GetFileInformationByHandleEx(SafeFileHandle file, int kind, out AttributeTag info, int size);
}
