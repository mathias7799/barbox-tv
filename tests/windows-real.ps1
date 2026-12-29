# The whole thing on a real Windows: the lines people paste, the real folders, a real Chrome and a real Edge.
#
#   powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows-real.ps1 -ThrowAway
#
# Only for a computer that is thrown away afterwards, like a test runner: it uses the person's own folders, ends BarBox
# by force, presses keys, and hides Chrome to see that Edge is used. Needs Node, and an administrator to ask Windows what
# keeps it awake. Pictures of the screen are left in the folder "pictures".
param([switch]$ThrowAway)
if (-not $ThrowAway) { Write-Host 'Only on a computer that is thrown away afterwards: add -ThrowAway.'; exit 2 }

$ErrorActionPreference = 'Stop'
$script:failed = 0
$script:passed = 0
function Test-That {
    param([string]$What, [bool]$Good, [string]$Seen)
    if ($Good) { $script:passed++; Write-Host "  ok     $What" }
    else { $script:failed++; Write-Host "  FAILED $What  $Seen" }
}
function Wait-Until {
    param([int]$Seconds, [scriptblock]$Test)
    for ($n = 0; $n -lt $Seconds * 2; $n++) { if (& $Test) { return $true }; Start-Sleep -Milliseconds 500 }
    return $false
}

Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$pictures = Join-Path (Get-Location) 'pictures'
[void](New-Item -ItemType Directory -Force -Path $pictures)
function Save-Picture {
    param([string]$Name)
    try {
        $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
        $picture = New-Object System.Drawing.Bitmap($b.Width, $b.Height)
        $draw = [System.Drawing.Graphics]::FromImage($picture)
        $draw.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
        $picture.Save((Join-Path $pictures "$Name.png"))
        $draw.Dispose(); $picture.Dispose()
    } catch { Write-Host "  no picture: $($_.Exception.Message)" }
}

$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$folder = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'BarBox TV'
$box = Join-Path ([IO.Path]::GetTempPath()) ('barbox-real-' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
[void](New-Item -ItemType Directory -Path $box)
$enter = Join-Path $box 'enter.txt'
Set-Content -LiteralPath $enter -Value ''
$out = Join-Path $box 'out.txt'

# A line typed in a new PowerShell window, with the execution policy a new Windows has, and Enter pressed when asked.
function Invoke-Pasted {
    param([string]$Line)
    $process = Start-Process -FilePath $powershell -ArgumentList ('-NoProfile -ExecutionPolicy Restricted -Command "' + $Line + '"') -RedirectStandardInput $enter -RedirectStandardOutput $out -PassThru -WindowStyle Minimized
    [void]$process.Handle
    if (-not $process.WaitForExit(120000)) { Stop-Process -Id $process.Id -Force; return 'did not end' }
    return [string](Get-Content -Raw -LiteralPath $out)
}

# What the computer looks like in the places a set-up could have changed.
function Get-Trace {
    $local = [Environment]::GetFolderPath('LocalApplicationData')
    $lines = @(Get-ChildItem -LiteralPath $local -Force | ForEach-Object { "local $($_.Name)" })
    foreach ($place in @('Startup', 'Programs', 'Desktop', 'CommonStartup', 'CommonPrograms', 'CommonDesktopDirectory')) {
        $path = [Environment]::GetFolderPath($place)
        if ($path -and (Test-Path -LiteralPath $path)) { $lines += @(Get-ChildItem -LiteralPath $path -Recurse -Force | ForEach-Object { "$place $($_.FullName)" }) }
    }
    foreach ($key in @('HKCU:\Software\Microsoft\Windows\CurrentVersion\Run', 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run', 'HKCU:\Control Panel\Desktop')) {
        $item = Get-Item -LiteralPath $key -ErrorAction SilentlyContinue
        if ($item) { $lines += @($item.GetValueNames() | Where-Object { $_ -notmatch 'EdgeAutoLaunch|TranscodedImage' } | ForEach-Object { "$key $_ = $($item.GetValue($_) -join ',')" }) }
    }
    $lines += @(powercfg /query | Where-Object { $_ -match '0x' })
    $lines += @(Get-ExecutionPolicy -List | ForEach-Object { "$($_.Scope) $($_.ExecutionPolicy)" })
    $lines += @(Get-NetFirewallProfile | ForEach-Object { "firewall $($_.Name) $($_.Enabled)" })
    return $lines
}

function Get-Browsers { @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine -match 'BarBox TV\\profiles' -and $_.CommandLine -notmatch '--type=' }) }
function Get-Players { @(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { $_.CommandLine -and $_.CommandLine -match 'player\.ps1.*Start' }) }
# The page is one plain colour, #112233, so anything else on the screen lies over it: a window, the taskbar, a bubble.
function Get-Covered {
    $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    $picture = New-Object System.Drawing.Bitmap($b.Width, $b.Height)
    $draw = [System.Drawing.Graphics]::FromImage($picture)
    $draw.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
    $covered = 0; $seen = 0
    for ($x = 4; $x -lt $b.Width; $x += 40) { for ($y = 4; $y -lt $b.Height; $y += 25) { $seen++; $c = $picture.GetPixel($x, $y); if ("$($c.R),$($c.G),$($c.B)" -ne '17,34,51') { $covered++ } } }
    $draw.Dispose(); $picture.Dispose()
    return [int](100 * $covered / $seen)
}
function Test-Uncovered {
    param([string]$When)
    $good = Wait-Until 20 { (Get-Covered) -eq 0 }
    Test-That "nothing lies over it $When" $good "$(Get-Covered) % is covered"
}
Add-Type -Namespace Real -Name Window -MemberDefinition '[DllImport("user32.dll")] public static extern bool ShowWindowAsync(IntPtr window, int how);'

function Send-AltF4 {
    # To the window in front, as a person would; brought in front first, since nobody has clicked on it here.
    $id = @(Get-Browsers)[0].ProcessId
    [void](New-Object -ComObject WScript.Shell).AppActivate([int]$id)
    Start-Sleep -Milliseconds 700
    [System.Windows.Forms.SendKeys]::SendWait('%{F4}')
}

$port = 18490
$log = Join-Path $box 'said.log'
$env:BARBOX_TV_ADDRESS = "http://127.0.0.1:$port/"
function Start-Server { Start-Process -FilePath node -ArgumentList "`"$(Join-Path $PSScriptRoot 'page-server.mjs')`" $port `"$log`"" -PassThru -WindowStyle Hidden }
$server = Start-Server
try {
    [void](Wait-Until 20 { try { [void](Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:$port/windows"); $true } catch { $false } })
    Write-Host ("Windows $([Environment]::OSVersion.Version), PowerShell $($PSVersionTable.PSVersion), screens: " + (([System.Windows.Forms.Screen]::AllScreens | ForEach-Object { "$($_.DeviceName) $($_.Bounds)" }) -join '; '))

    Write-Host 'The question on each screen'
    # Only asked with more than one screen, so it is called by itself here, and answered by another program with the keyboard.
    $env:BARBOX_TV_LIBRARY = '1'
    . (Join-Path (Split-Path -Parent $PSScriptRoot) 'windows.ps1')
    $env:BARBOX_TV_LIBRARY = $null
    $here = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
    foreach ($key in @(@('{ENTER}', $true, 'yes'), @('n', $false, 'no'), @('{ESC}', $false, 'esc'))) {
        $picture = Join-Path $pictures "question-$($key[2]).png"
        $press = "Add-Type -AssemblyName System.Windows.Forms, System.Drawing; Start-Sleep 4; `$p = New-Object System.Drawing.Bitmap($($here.Width), $($here.Height)); [System.Drawing.Graphics]::FromImage(`$p).CopyFromScreen(0, 0, 0, 0, `$p.Size); `$p.Save('$picture'); [void](New-Object -ComObject WScript.Shell).AppActivate('BarBox TV'); Start-Sleep 1; [System.Windows.Forms.SendKeys]::SendWait('$($key[0])')"
        [void](Start-Process -FilePath $powershell -ArgumentList "-NoProfile -Command `"$press`"" -PassThru -WindowStyle Hidden)
        Test-That "$($key[0]) answers $($key[1])" ((Show-ScreenQuestion "0,0,$($here.Width),$($here.Height)") -eq $key[1])
    }

    foreach ($browser in @('Google Chrome', 'Microsoft Edge')) {
        Write-Host $browser
        if ($browser -eq 'Microsoft Edge') {
            # As on a computer where nobody has installed Chrome.
            foreach ($key in @('HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\chrome.exe', 'HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\chrome.exe')) { if (Test-Path -LiteralPath $key) { Rename-Item -LiteralPath $key -NewName 'chrome-hidden.exe' } }
            foreach ($path in @("$env:ProgramFiles\Google\Chrome", "${env:ProgramFiles(x86)}\Google\Chrome")) { if (Test-Path -LiteralPath $path) { Rename-Item -LiteralPath $path -NewName 'Chrome-hidden' } }
        }
        $short = $browser.Split(' ')[1].ToLower()
        Set-Content -LiteralPath $log -Value $null
        $said = { @(Get-Content -LiteralPath $log -ErrorAction SilentlyContinue | Where-Object { $_ } | ForEach-Object { $_ | ConvertFrom-Json }) }
        $opened = { @(& $said | Where-Object { $_.opened }) }
        $before = Get-Trace

        $text = Invoke-Pasted "irm http://127.0.0.1:$port/windows | iex"
        Write-Host (($text -split "`r?`n" | ForEach-Object { "    | $_" }) -join "`n")
        Test-That 'irm | iex sets up, with this browser' ($text -match "- BarBox .*$browser" -and (Test-Path -LiteralPath (Join-Path $folder 'settings.json')))
        Test-That 'and opens BarBox' (Wait-Until 60 { @(& $opened).Count -ge 1 }) ([string](Get-Content -Raw -LiteralPath (Join-Path $folder 'log.txt') -ErrorAction SilentlyContinue))
        Test-That 'over the whole screen' (Wait-Until 20 { @(& $said | Where-Object { $_.place -and $_.place[2] -eq $_.screen[0] -and $_.place[3] -eq $_.screen[1] }).Count -ge 1 }) ([string](Get-Content -LiteralPath $log | Select-Object -Last 1))
        Test-That 'with sound, without a click' (Wait-Until 10 { @(& $said | Where-Object { $_.sound -eq 'running' }).Count -ge 1 })
        Save-Picture "$short-1-open"
        Test-Uncovered 'after the set-up'
        $code = [string]@(& $opened)[0].opened

        $requests = (powercfg /requests) -join "`n"
        Test-That 'screen and sleep are held off' ($requests -match '(?s)DISPLAY:.*?powershell\.exe.*?SYSTEM:' -and $requests -match '(?s)SYSTEM:.*?powershell\.exe.*?AWAYMODE:') $requests

        # A browser writes a new cookie down within 30 seconds.
        Start-Sleep -Seconds 35
        $count = @(& $opened).Count
        $from = Get-Date
        Send-AltF4
        $back = Wait-Until 30 { @(& $opened).Count -gt $count }
        Test-That "Alt+F4 once: it comes back, after $([int]((Get-Date) - $from).TotalSeconds) s" $back ([string](Get-Content -Raw -LiteralPath (Join-Path $folder 'log.txt')))
        Test-That 'and remembers its code' (@(& $opened)[-1].opened -eq $code -and @(& $opened)[-1].remembered)

        Test-Uncovered 'after Alt+F4'

        $count = @(& $opened).Count
        [void][Real.Window]::ShowWindowAsync((Get-Process -Id @(Get-Browsers)[0].ProcessId).MainWindowHandle, 6)
        Start-Sleep -Seconds 40
        Test-That 'minimized: left alone while somebody uses the computer' (@(& $opened).Count -eq $count)
        Test-That 'but back within a minute or so' (Wait-Until 45 { @(& $opened).Count -gt $count })
        Test-Uncovered 'after that'

        Start-Sleep -Seconds 5
        $count = @(& $opened).Count
        $from = Get-Date
        Stop-Process -Id @(Get-Browsers)[0].ProcessId -Force
        $back = Wait-Until 30 { @(& $opened).Count -gt $count }
        Test-That "a crash: it comes back, after $([int]((Get-Date) - $from).TotalSeconds) s" $back
        Test-That 'and remembers its code' (@(& $opened)[-1].opened -eq $code -and @(& $opened)[-1].remembered)
        Test-Uncovered 'after a crash'
        Save-Picture "$short-2-after-crash"

        # The power goes, and somebody signs in again: Windows opens what is in the Startup folder. The network is late.
        Get-Players | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
        Get-Browsers | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
        Stop-Process -Id $server.Id -Force
        Start-Sleep -Seconds 3
        $count = @(& $opened).Count
        Invoke-Item -LiteralPath (Join-Path ([Environment]::GetFolderPath('Startup')) 'BarBox TV.lnk')
        Start-Sleep -Seconds 15
        $server = Start-Server
        Test-That 'the shortcut in the Startup folder opens it, also when the network comes later' (Wait-Until 60 { @(& $opened).Count -gt $count })
        Test-That 'and it remembers its code from last time' (@(& $opened)[-1].opened -eq $code -and @(& $opened)[-1].remembered)
        Test-That 'no window but BarBox is on the screen' (@(Get-Process powershell -ErrorAction SilentlyContinue | Where-Object { $_.Id -in @(Get-Players | ForEach-Object { $_.ProcessId }) -and $_.MainWindowHandle -ne [IntPtr]::Zero }).Count -eq 0)
        Test-Uncovered 'after sign-in'
        Start-Sleep -Seconds 20
        Save-Picture "$short-3-signed-in-again"

        $count = @(& $opened).Count
        Send-AltF4
        [void](Wait-Until 30 { @(& $opened).Count -gt $count })
        Start-Sleep -Seconds 5
        Send-AltF4
        Test-That 'Alt+F4 twice: it stays closed' ((Wait-Until 30 { @(Get-Players).Count -eq 0 }) -and @(Get-Browsers).Count -eq 0) ([string](Get-Content -Raw -LiteralPath (Join-Path $folder 'log.txt')))
        $count = @(& $opened).Count
        Start-Sleep -Seconds 8
        Test-That 'and is not opened again' (@(& $opened).Count -eq $count)
        Test-That 'Windows may sleep again' (((powercfg /requests) -join "`n") -notmatch 'powershell\.exe')

        # Removed while it is open, as somebody would.
        Invoke-Item -LiteralPath (Join-Path ([Environment]::GetFolderPath('Desktop')) 'BarBox TV.lnk')
        Test-That 'the shortcut on the desktop opens it' (Wait-Until 40 { @(& $opened).Count -gt $count })
        $text = Invoke-Pasted "& ([scriptblock]::Create((irm http://127.0.0.1:$port/windows))) -Remove"
        Write-Host (($text -split "`r?`n" | ForEach-Object { "    | $_" }) -join "`n")
        Test-That 'the -Remove line removes it and closes it' (@(Get-Players).Count -eq 0 -and @(Get-Browsers).Count -eq 0 -and -not (Test-Path -LiteralPath $folder))
        # The runner has Firefox, whose own scheduled task makes this folder whenever it likes.
        $firefox = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Mozilla'
        if (Test-Path -LiteralPath $firefox) { Write-Host "  Firefox's folder: $((Get-ChildItem -LiteralPath $firefox -Recurse -Force | Select-Object -First 6 | ForEach-Object { $_.FullName }) -join '; ')" }
        $left = @(Compare-Object $before (Get-Trace) | Where-Object { $_.InputObject -ne 'local Mozilla' } | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" })
        $running = @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine -match 'BarBox TV' } | ForEach-Object { "$($_.Name) $($_.CommandLine)" })
        Test-That 'no process of it is left' ($running.Count -eq 0) ($running -join '; ')
        Test-That 'and the computer is as it was' ($left.Count -eq 0) ($left -join '; ')
        Save-Picture "$short-4-removed"
        $text = Invoke-Pasted "& ([scriptblock]::Create((irm http://127.0.0.1:$port/windows))) -Remove"
        Test-That 'removing it once more is harmless' ($text -match 'not on this computer')
    }
} finally {
    if ($script:failed -gt 0) { Get-Content -LiteralPath (Join-Path $folder 'log.txt') -ErrorAction SilentlyContinue; Get-Content -LiteralPath $log -ErrorAction SilentlyContinue | Select-Object -Last 15 }
    Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue
    # Anything still running would keep the test runner waiting.
    Get-Process chrome, msedge, crashpad_handler -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "  still here at the end: $($_.Name) $($_.Id)"; Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue }
}
Write-Host "$script:passed passed, $script:failed failed"
if ($script:failed -gt 0) { exit 1 }
