# Operate only the test process. Use the messages sent by the Windows shell
# and the actual menu's command IDs, without moving the mouse or sending keys.
param([int]$ProcessID, [string]$Action)

$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class Dashboard {
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern IntPtr FindWindowEx(IntPtr parent, IntPtr prev, string cls, string title);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);
    [DllImport("user32.dll")] static extern IntPtr SendMessage(IntPtr h, uint msg, IntPtr w, IntPtr l);
    [StructLayout(LayoutKind.Sequential)] struct RECT { public int Left, Top, Right, Bottom; }
    [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int w, int height, uint flags);
    [DllImport("user32.dll")] static extern int GetMenuItemCount(IntPtr menu);
    [DllImport("user32.dll")] static extern int GetMenuItemID(IntPtr menu, int pos);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetMenuString(IntPtr menu, int pos, StringBuilder text, int len, uint flags);

    public static IntPtr Window(uint pid, IntPtr parent, string cls, string title) {
        IntPtr h = IntPtr.Zero;
        while ((h = FindWindowEx(parent, h, cls, title)) != IntPtr.Zero) {
            uint owner;
            GetWindowThreadProcessId(h, out owner);
            if (owner == pid) return h;
        }
        return IntPtr.Zero;
    }
    public static bool Visible(IntPtr h) {
        return h != IntPtr.Zero && IsWindowVisible(h);
    }
    public static string Rect(IntPtr h) {
        RECT r;
        if (!GetWindowRect(h, out r)) throw new Exception("The test window does not exist");
        return "[" + r.Left + "," + r.Top + "," + r.Right + "," + r.Bottom + "]";
    }
    public static void Place(IntPtr h, int x, int y, int w, int height) {
        if (!SetWindowPos(h, IntPtr.Zero, x, y, w, height, 0x14)) throw new Exception("Cannot move the test window"); // no activation, same order
    }
    public static void Post(IntPtr h, uint msg, int w, int l) {
        if (h == IntPtr.Zero || !PostMessage(h, msg, (IntPtr)w, (IntPtr)l))
            throw new Exception("Cannot send a window message to the test application");
    }
    public static int Command(IntPtr popup, string label) {
        IntPtr menu = SendMessage(popup, 0x01E1, IntPtr.Zero, IntPtr.Zero); // MN_GETHMENU
        var text = new StringBuilder(128);
        for (int i = 0; i < GetMenuItemCount(menu); i++) {
            GetMenuString(menu, i, text, text.Capacity, 0x400);
            if (text.ToString() == label) return GetMenuItemID(menu, i);
        }
        return -1;
    }
}
'@

$windowClass = 'WailsWebviewWindow'
$widgetClass = 'TokenDashboardNativeWidget'
if ($Action -eq 'Has widget') {
    $w = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $widgetClass, 'Token Dashboard Widget')
    if ([Dashboard]::Visible($w)) { Write-Output 'true' } else { Write-Output 'false' }
    return
}
if ($Action -eq 'Close widget') {
    Write-Output 'watching'
    do {
        Start-Sleep -Milliseconds 10
        $w = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $widgetClass, 'Token Dashboard Widget')
    } until ([Dashboard]::Visible($w))
    [Dashboard]::Post($w, 0x10, 0, 0) # WM_CLOSE
    return
}
if ($Action -eq 'Open dashboard') {
    $w = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $widgetClass, 'Token Dashboard Widget')
    [Dashboard]::Post($w, 0x202, 0, (200 -shl 16) + 8) # WM_LBUTTONUP on the handle at the left edge
    return
}
if ($Action -eq 'Widget rect') {
    [Dashboard]::Rect([Dashboard]::Window($ProcessID, [IntPtr]::Zero, $widgetClass, 'Token Dashboard Widget'))
    return
}
$main = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $windowClass, 'Token Dashboard v1.0.0')
if ($Action -eq 'Main rect') {
    [Dashboard]::Rect($main)
    return
}
if ($Action -eq 'Move main') {
    [Dashboard]::Place($main, 10, 20, 900, 600)
    return
}
if ($Action -eq 'Close main') {
    [Dashboard]::Post($main, 0x10, 0, 0) # WM_CLOSE
    return
}
for ($i = 0; $i -lt 100; $i++) {
    $tray = [Dashboard]::Window($ProcessID, [IntPtr](-3), $windowClass, $null)
    if ($tray -ne [IntPtr]::Zero) { break }
    Start-Sleep -Milliseconds 100
}
if ($Action -eq 'Click') {
    [Dashboard]::Post($tray, 0x401, 0, 0x202) # WM_LBUTTONUP
    return
}
[Dashboard]::Post($tray, 0x401, 0, 0x205) # WM_RBUTTONUP
try {
    for ($i = 0; $i -lt 50; $i++) {
        $popup = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, '#32768', $null)
        if ($popup -ne [IntPtr]::Zero) {
            $command = [Dashboard]::Command($popup, $Action)
            if ($command -gt 0) { break }
        }
        Start-Sleep -Milliseconds 100
    }
    if ($command -le 0) { throw "Missing tray menu item: $Action" }
} finally {
    [Dashboard]::Post($tray, 0x1F, 0, 0) # WM_CANCELMODE
}
[Dashboard]::Post($tray, 0x111, $command, 0) # WM_COMMAND
