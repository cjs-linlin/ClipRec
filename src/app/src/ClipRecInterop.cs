using System;
using System.IO;
using System.Runtime.InteropServices;

public static class ClipRecTaskbarIdentity
{
    [DllImport("shell32.dll", CharSet = CharSet.Unicode)]
    public static extern int SetCurrentProcessExplicitAppUserModelID(string id);

    // A hosted WPF window needs its own Shell identity as well as Window.Icon.
    // Otherwise the taskbar group can use powershell.exe's fallback icon.
    public static IDisposable SetWindowIdentity(IntPtr window, string executable, string icon)
    {
        if (window == IntPtr.Zero) throw new ArgumentException("Missing window handle.");
        return new WindowIdentity(window, Path.GetFullPath(executable), Path.GetFullPath(icon));
    }

    [StructLayout(LayoutKind.Sequential, Pack = 4)]
    struct PropertyKey
    {
        public Guid Format;
        public uint Id;
        public PropertyKey(uint id) { Format = new Guid("9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3"); Id = id; }
    }

    // PROPVARIANT is 24 bytes on the supported Windows x64 runtime.
    [StructLayout(LayoutKind.Explicit, Size = 24)]
    struct PropertyValue
    {
        [FieldOffset(0)] public ushort Type;
        [FieldOffset(8)] public IntPtr Text;
    }

    [ComImport, Guid("886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IPropertyStore
    {
        void GetCount(out uint count);
        void GetAt(uint index, out PropertyKey key);
        void GetValue(ref PropertyKey key, out PropertyValue value);
        void SetValue(ref PropertyKey key, ref PropertyValue value);
        void Commit();
    }

    [DllImport("shell32.dll", PreserveSig = false)]
    static extern void SHGetPropertyStoreForWindow(IntPtr window, ref Guid iid, out IPropertyStore store);

    sealed class WindowIdentity : IDisposable
    {
        IPropertyStore store;
        public WindowIdentity(IntPtr window, string executable, string icon)
        {
            if (!File.Exists(executable) || !File.Exists(icon)) throw new FileNotFoundException("Missing taskbar executable or icon.");
            Guid iid = typeof(IPropertyStore).GUID;
            SHGetPropertyStoreForWindow(window, ref iid, out store);
            try
            {
                // Set relaunch metadata before ID: assigning ID notifies the
                // Shell to refresh the taskbar group's display information.
                Set(2, "\"" + executable + "\"");
                Set(3, icon + ",0");
                Set(4, "ClipRec");
                Set(5, "ClipRec.Editor.v02");
            }
            catch { Dispose(); throw; }
        }

        void Set(uint id, string text)
        {
            PropertyKey key = new PropertyKey(id);
            PropertyValue value = new PropertyValue();
            if (text != null) { value.Type = 31; value.Text = Marshal.StringToCoTaskMemUni(text); }
            try { store.SetValue(ref key, ref value); }
            finally { if (value.Text != IntPtr.Zero) Marshal.FreeCoTaskMem(value.Text); }
        }

        public void Dispose()
        {
            if (store == null) return;
            try
            {
                // Clear properties while the HWND still exists. VT_EMPTY
                // releases the values owned by the window's property store.
                foreach (uint id in new uint[] { 5, 2, 3, 4 }) Set(id, null);
            }
            finally { Marshal.ReleaseComObject(store); store = null; }
        }
    }
}
