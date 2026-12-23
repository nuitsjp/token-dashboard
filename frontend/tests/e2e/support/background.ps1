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
    $w = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $widgetClass, 'Token Dashboard Widget')
    [Dashboard]::Post($w, 0x10, 0, 0) # WM_CLOSE
    return
}
if ($Action -eq 'Close main') {
    $main = [Dashboard]::Window($ProcessID, [IntPtr]::Zero, $windowClass, 'Token Dashboard v1.0.0')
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
