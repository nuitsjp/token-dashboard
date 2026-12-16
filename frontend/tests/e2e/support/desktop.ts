import { spawn, spawnSync } from 'node:child_process';

// Drives the installed desktop app through Windows UI Automation. The production build
// has no remote debugging port, so the window is read as Windows sees it.
export function powershell(script: string): string {
  const result = spawnSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-EncodedCommand', Buffer.from(script, 'utf16le').toString('base64')], { encoding: 'utf8' });
  if (result.status !== 0) throw new Error(`PowerShell failed: ${result.stderr || result.stdout}`);
  return result.stdout.trim();
}

const quote = (value: string) => `'${value.replaceAll("'", "''")}'`;

// Starts the app, or shows the window of the running one (single-instance hand-off).
export function launch(exe: string, env: NodeJS.ProcessEnv) {
  spawn(exe, [], { env, detached: true, stdio: 'ignore' }).unref();
}

export function appProcesses(exe: string): number[] {
  const out = powershell(`@(Get-Process token-dashboard -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq ${quote(exe)} } | ForEach-Object { $_.Id }) -join ','`);
  return out ? out.split(',').map(Number) : [];
}

// React may split one sentence into several text nodes; `text` joins them back.
export interface WindowState { title: string; names: string[]; text: string; hubURL: string }

// Wait for the Dashboard heading as well as the navigation link.
export function windowState(pid: number, readConnection = false): WindowState {
  return JSON.parse(powershell(`
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$A = [System.Windows.Automation.AutomationElement]
$win = $null
for ($i = 0; $i -lt 40 -and -not $win; $i++) {
  $win = $A::RootElement.FindFirst('Children', (New-Object System.Windows.Automation.PropertyCondition($A::ProcessIdProperty, ${pid})))
  if (-not $win) { Start-Sleep -Milliseconds 500 }
}
if (-not $win) { throw 'window not found' }
$names = @()
for ($i = 0; $i -lt 40; $i++) {
  $names = @($win.FindAll('Descendants', [System.Windows.Automation.Condition]::TrueCondition) | ForEach-Object { $_.Current.Name } | Where-Object { $_ })
  if (@($names -eq 'Dashboard').Count -ge 2) { break }
  Start-Sleep -Milliseconds 500
}
$url = ''
if (${readConnection ? '$true' : '$false'}) {
  $link = $win.FindFirst('Descendants', (New-Object System.Windows.Automation.PropertyCondition($A::NameProperty, 'Connection')))
  $link.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
  function Wait-ConnectionControl([string]$label) {
    $match = New-Object System.Windows.Automation.PropertyCondition($A::NameProperty, $label)
    for ($attempt = 0; $attempt -lt 40; $attempt++) {
      $control = $win.FindFirst('Descendants', $match)
      if ($control) { return $control }
      Start-Sleep -Milliseconds 250
    }
    throw "Missing connection control: $label"
  }
  $hub = Wait-ConnectionControl 'Edit Hub connection'
  $hub.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
  $details = Wait-ConnectionControl 'Connection details'
  $details.GetCurrentPattern([System.Windows.Automation.ExpandCollapsePattern]::Pattern).Expand()
  $condition = New-Object System.Windows.Automation.AndCondition(
    (New-Object System.Windows.Automation.PropertyCondition($A::NameProperty, 'Hub URL')),
    (New-Object System.Windows.Automation.PropertyCondition($A::ControlTypeProperty, [System.Windows.Automation.ControlType]::Edit)))
  for ($i = 0; $i -lt 40 -and -not $url; $i++) {
    $edit = $win.FindFirst('Descendants', $condition)
    if ($edit) { $url = $edit.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern).Current.Value }
    if (-not $url) { Start-Sleep -Milliseconds 250 }
  }
}
@{ title = $win.Current.Name; names = $names; text = ($names -join ''); hubURL = [string]$url } | ConvertTo-Json -Compress
`));
}

export function pressButton(pid: number, name: string) {
  powershell(`
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$A = [System.Windows.Automation.AutomationElement]
$win = $A::RootElement.FindFirst('Children', (New-Object System.Windows.Automation.PropertyCondition($A::ProcessIdProperty, ${pid})))
$button = $win.FindFirst('Descendants', (New-Object System.Windows.Automation.PropertyCondition($A::NameProperty, ${quote(name)})))
if (-not $button) { throw 'button not found' }
$button.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
`);
}

export async function waitFor<T>(what: string, probe: () => T | undefined | false, timeoutMs = 60_000): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const value = probe();
    if (value) return value;
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await new Promise(done => setTimeout(done, 500));
  }
}
