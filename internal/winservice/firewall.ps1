$ErrorActionPreference = 'Stop'
$policy = New-Object -ComObject HNetCfg.FwPolicy2
$rules = $policy.Rules
$name = $env:TD_FW_NAME
$program = $env:TD_FW_PROGRAM
$port = [int]$env:TD_FW_PORT
$profiles = [int]$env:TD_FW_PROFILES
$wanted = $port -ne 0 -and $profiles -ne 0
$marker = 'Managed by Token Dashboard for incoming Hub connections.'
$owned = $null
$broader = $false
$covered = 0
foreach ($r in $rules) {
    if ($r.Name -eq $name) {
        if ($owned -or $r.Description -ne $marker -or $r.ApplicationName -notin @($env:TD_FW_DESKTOP, $env:TD_FW_SERVICE)) {
            throw 'Conflicting rule name'
        }
        $owned = $r
        continue
    }
    if (!$r.Enabled -or $r.Direction -ne 1 -or $r.Action -ne 1 -or $r.Protocol -notin @(6, 256)) { continue }
    if ($r.ApplicationName -ne $program) {
        if (!$r.ApplicationName -and !$r.ServiceName -and $r.LocalPorts -eq [string]$port) { $broader = $true }
        continue
    }
    if ($r.Protocol -eq 256 -or $r.LocalPorts -eq '*' -or ($r.LocalPorts -split ',') -contains [string]$port) {
        if ($r.LocalPorts -ne [string]$port -or ($r.Profiles -band 7 -band (-bnot $profiles))) { $broader = $true }
        if ($r.RemoteAddresses -eq '*' -and $r.LocalAddresses -eq '*' -and !$r.ServiceName -and !$r.Interfaces -and $r.InterfaceTypes -eq 'All') {
            $covered = $covered -bor $r.Profiles
        }
    }
}
$needed = $wanted -and ($covered -band $profiles) -ne $profiles
$matchesRule = $owned -and $owned.ApplicationName -eq $program -and $owned.Enabled -and $owned.Direction -eq 1 -and $owned.Action -eq 1 -and $owned.Protocol -eq 6 -and $owned.LocalPorts -eq [string]$port -and $owned.Profiles -eq $profiles
$change = if ($needed) { !$matchesRule } else { $null -ne $owned }
if ($change -and $env:TD_FW_WRITE -eq 'true') {
    if ($owned) { $rules.Remove($name) }
    if ($needed) {
        $rule = New-Object -ComObject HNetCfg.FWRule
        $rule.Name = $name
        $rule.Description = $marker
        $rule.ApplicationName = $program
        $rule.Protocol = 6
        $rule.LocalPorts = [string]$port
        $rule.Profiles = $profiles
        $rule.Direction = 1
        $rule.Action = 1
        $rule.Enabled = $true
        $rules.Add($rule)
    }
}
$state = if ($change -and !$needed) { 'Removal pending' }
    elseif (!$wanted) { 'No app rule' }
    elseif ($change) { 'Not configured' }
    elseif (!$needed) { 'Allowed by existing rule' }
    else { 'Allowed' }
foreach ($profile in 1,2,4) {
    if ($wanted -and ($profiles -band $profile) -and $policy.BlockAllInboundTraffic($profile)) { $state = 'Blocked by policy' }
}
[PSCustomObject]@{ State = $state; Broader = $broader; Change = $change } | ConvertTo-Json -Compress
