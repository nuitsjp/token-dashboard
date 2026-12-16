//go:build windows

package notifications

import (
	"context"
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// SendWindowsToast displays a Windows native toast notification asynchronously without blocking the caller.
func SendWindowsToast(appID string, ev Event) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if appID == "" {
			appID = "io.github.nuitsjp.token-dashboard"
		}
		payload := toastXML(appID, ev)
		script := fmt.Sprintf(`
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml('%s')
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('%s').Show($toast)
`, payload, strings.ReplaceAll(appID, "'", "''"))
		encoded := encodeUTF16LEBase64(script)
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		_ = cmd.Run()
	}()
}

func encodeUTF16LEBase64(s string) string {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func toastXML(appID string, ev Event) string {
	audio := ""
	if ev.Silent {
		audio = "<audio silent=\"true\"/>"
	}
	var activate, actions string
	if ev.Kind == "update_ready" {
		// Windows opens the installed app with --show. No URI can apply an update.
		uri := xmlEscape(appID) + ".updates:review"
		activate = ` activationType="protocol" launch="` + uri + `"`
		actions = `<actions><action content="Review updates" activationType="protocol" arguments="` + uri + `"/></actions>`
	}
	return fmt.Sprintf(`<toast%s><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual>%s%s</toast>`, activate, xmlEscape(ev.Title), xmlEscape(ev.Body), actions, audio)
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;")
	return r.Replace(s)
}
