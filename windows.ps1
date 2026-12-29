# BarBox TV for Windows 10 and 11: turns this computer into a player for the bar's TVs.
#
#   irm https://tv.barbox.dk/windows | iex                                          set up, or set up again
#   & ([scriptblock]::Create((irm https://tv.barbox.dk/windows))) -Remove           remove everything again
#
# It only writes in your own user folder, installs nothing and needs no administrator. What it writes is listed in
# README.md. MIT licence, https://tv.barbox.dk/
#
# Written for Windows PowerShell 5.1, which is part of Windows. This file is plain ASCII on purpose: 5.1 guesses the
# encoding of what it reads, so the Danish letters are written {ae} {oe} {aa} and put in when a text is shown.
# Everything is a function until the last lines, so a download that breaks off half way does nothing.

param([switch]$Remove)

# ---- Shared by the set-up and the player: these functions are also written into player.ps1 --------------------------

function Get-Text {
    param([string]$Danish, [string]$English)
    if ((Get-UICulture).Name -notlike 'da*') { return $English }
    return $Danish.Replace('{ae}', [string][char]0xE6).Replace('{oe}', [string][char]0xF8).Replace('{aa}', [string][char]0xE5).Replace('{AE}', [string][char]0xC6).Replace('{OE}', [string][char]0xD8).Replace('{AA}', [string][char]0xC5).Replace('{ee}', [string][char]0xE9)
}

function Write-Text {
    param([string]$Danish, [string]$English)
    Write-Host (Get-Text $Danish $English)
}

# Where everything is kept. The tests set BARBOX_TV_TEST_FOLDER, so they touch nothing of the person's own.
function Get-Places {
    if ($env:BARBOX_TV_TEST_FOLDER) {
        $root = $env:BARBOX_TV_TEST_FOLDER
        return @{ Folder = (Join-Path $root 'BarBox TV'); Startup = (Join-Path $root 'Startup'); Programs = (Join-Path $root 'Programs'); Desktop = (Join-Path $root 'Desktop') }
    }
    $local = [Environment]::GetFolderPath('LocalApplicationData')
    if (-not $local) { throw 'Windows does not say where this user keeps its programs.' }
    return @{
        Folder = (Join-Path $local 'BarBox TV')
        Startup = [Environment]::GetFolderPath('Startup')
        Programs = [Environment]::GetFolderPath('Programs')
        Desktop = [Environment]::GetFolderPath('Desktop')
    }
}

function Write-Note {
    param([string]$Text)
    $file = Join-Path (Get-Places).Folder 'log.txt'
    try { Add-Content -LiteralPath $file -Value ((Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text) -Encoding UTF8 } catch { }
}

function Get-BrowserKind {
    param([string]$Path)
    if ($Path -like '*msedge.exe') { return 'edge' }
    if ($Path -like '*\Chromium\*') { return 'chromium' }
    return 'chrome'
}

function Get-BrowserName {
    param([string]$Path)
    switch (Get-BrowserKind $Path) { 'edge' { 'Microsoft Edge' } 'chromium' { 'Chromium' } default { 'Google Chrome' } }
}

# Chrome first, then Edge, which every Windows has, then Chromium. Nothing is returned when there is none.
function Find-Browser {
    foreach ($exe in @('chrome.exe', 'msedge.exe')) {
        $places = @()
        foreach ($hive in @('HKCU:', 'HKLM:')) {
            $key = "$hive\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\$exe"
            if (Test-Path -LiteralPath $key) { $places += [string](Get-Item -LiteralPath $key).GetValue('') }
        }
        $inside = if ($exe -eq 'chrome.exe') { 'Google\Chrome\Application\chrome.exe' } else { 'Microsoft\Edge\Application\msedge.exe' }
        foreach ($root in @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:LOCALAPPDATA)) {
            if ($root) { $places += (Join-Path $root $inside) }
        }
        foreach ($place in $places) {
            $place = $place.Trim('"')
            if ($place -and (Test-Path -LiteralPath $place -PathType Leaf)) { return $place }
        }
    }
    $chromium = Join-Path ([string]$env:LOCALAPPDATA) 'Chromium\Application\chrome.exe'
    if (Test-Path -LiteralPath $chromium -PathType Leaf) { return $chromium }
}

# One folder for each TV and kind of browser, so each TV remembers its own code.
function Get-ProfileFolder {
    param([string]$Browser, [int]$Number)
    return Join-Path (Get-Places).Folder ('profiles\' + (Get-BrowserKind $Browser) + '-' + $Number)
}

# What the browser is started with. $Place is "x,y,width,height" of the screen, or empty for a lone screen.
function Get-BrowserArguments {
    param([string]$Browser, [string]$Folder, [string]$Place, [string]$Address)
    $list = @(
        "--user-data-dir=$Folder", '--no-first-run', '--no-default-browser-check', '--noerrdialogs',
        '--hide-crash-restore-bubble', '--autoplay-policy=no-user-gesture-required', '--disable-features=Translate'
    )
    if ($Place) {
        # Aimed at the middle of the screen, as a small window: full screen then takes the screen the window is on. The
        # middle is also right when Windows and the browser count a scaled screen's corners differently.
        $at = @($Place.Split(',') | ForEach-Object { [int]$_ })
        $x = $at[0] + [int][Math]::Floor($at[2] / 2) - 200
        $y = $at[1] + [int][Math]::Floor($at[3] / 2) - 150
        $list += "--window-position=$x,$y"
        $list += '--window-size=400,300'
    }
    # Edge's --kiosk is always InPrivate and forgets the code, so Edge gets an app window in full screen instead.
    if ((Get-BrowserKind $Browser) -eq 'edge') { $list += '--start-fullscreen'; $list += "--app=$Address" }
    else { $list += '--kiosk'; $list += $Address }
    return $list
}

# One line for Windows: an argument with a space in it is put in quotes.
function Join-Arguments {
    param([string[]]$List)
    return (@($List | ForEach-Object { if ($_ -match '\s') { '"' + $_ + '"' } else { $_ } }) -join ' ')
}

# The screens Windows has now: Name, and Place as "x,y,width,height". Mirrored screens are one to Windows too.
function Get-Screens {
    Add-Type -AssemblyName System.Windows.Forms
    # .NET keeps the list until Windows' message about a change has been read.
    [System.Windows.Forms.Application]::DoEvents()
    foreach ($screen in [System.Windows.Forms.Screen]::AllScreens) {
        $b = $screen.Bounds
        [pscustomobject]@{ Name = $screen.DeviceName; Place = "$($b.X),$($b.Y),$($b.Width),$($b.Height)" }
    }
}

function Read-Settings {
    $file = Join-Path (Get-Places).Folder 'settings.json'
    if (-not (Test-Path -LiteralPath $file)) { return $null }
    return Get-Content -LiteralPath $file -Raw -Encoding UTF8 | ConvertFrom-Json
}

# The browser of one profile, whoever started it: not its helpers, which carry --type.
function Get-ProfileProcess {
    param([string]$Folder)
    $pattern = [regex]::Escape($Folder) + '(?![0-9])'
    Get-CimInstance -ClassName Win32_Process -Filter "Name='chrome.exe' OR Name='msedge.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -and $_.CommandLine -match $pattern -and $_.CommandLine -notmatch '--type=' }
}

function Stop-Browser {
    param([string]$Folder)
    $found = @(Get-ProfileProcess $Folder)
    if ($found.Count -eq 0) { return }
    # Asked nicely first: a browser that closes by itself saves the code it was just given.
    foreach ($one in $found) {
        $process = Get-Process -Id $one.ProcessId -ErrorAction SilentlyContinue
        if ($process) { try { [void]$process.CloseMainWindow(); [void]$process.WaitForExit(5000) } catch { } }
    }
    foreach ($one in @(Get-ProfileProcess $Folder)) { Stop-Process -Id $one.ProcessId -Force -ErrorAction SilentlyContinue }
}

# After a power cut the browser's own file says that it crashed, and it would offer to restore pages.
function Reset-CrashMark {
    param([string]$Folder)
    $file = Join-Path $Folder 'Default\Preferences'
    if (-not (Test-Path -LiteralPath $file)) { return }
    try {
        $text = [IO.File]::ReadAllText($file)
        $new = Get-CleanPreferences $text
        if ($new -cne $text) { [IO.File]::WriteAllText($file, $new, (New-Object System.Text.UTF8Encoding $false)) }
    } catch { }
}

function Get-CleanPreferences {
    param([string]$Text)
    return ($Text -replace '"exit_type":"[^"]*"', '"exit_type":"Normal"') -replace '"exited_cleanly":false', '"exited_cleanly":true'
}

# What to do when a TV's browser has gone. Closed by a person, it comes back at once; closed again within 20 seconds,
# it stays closed. One that cannot stay open is tried less often, so the computer is not kept busy with it.
function Get-NextStep {
    param([int]$Code, [double]$Lived, [bool]$ClosedBefore, [int]$Failures)
    if ($Code -eq 0 -and $Lived -ge 3) {
        if ($ClosedBefore -and $Lived -le 20) { return @{ Stop = $true; Wait = 0; ClosedBefore = $true; Failures = 0 } }
        return @{ Stop = $false; Wait = 1; ClosedBefore = $true; Failures = 0 }
    }
    if ($Lived -lt 10) { $Failures = $Failures + 1 } else { $Failures = 0 }
    $wait = if ($Failures -gt 5) { 30 } else { 2 }
    return @{ Stop = $false; Wait = $wait; ClosedBefore = $false; Failures = $Failures }
}

# Keeps screen and computer awake for as long as this program runs; Windows forgets it by itself when it ends, so no
# setting is ever changed. A screen saver is held off in the same way: for this session only, never saved.
function Set-Awake {
    param([bool]$On)
    try {
        if (-not ('BarBox.Power' -as [type])) {
            Add-Type -Namespace BarBox -Name Power -MemberDefinition @'
[DllImport("kernel32.dll")] public static extern uint SetThreadExecutionState(uint flags);
[DllImport("user32.dll")] public static extern bool SystemParametersInfo(uint action, uint param, IntPtr value, uint change);
[DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr window, IntPtr after, int x, int y, int width, int height, uint flags);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr window, out Edges edges);
public struct Edges { public int Left, Top, Right, Bottom; }
'@
        }
        # ES_CONTINUOUS (0x80000000), with ES_SYSTEM_REQUIRED (1) and ES_DISPLAY_REQUIRED (2). In decimal, because 5.1
        # reads the first one in hexadecimal as a negative number.
        $flags = if ($On) { [uint32]2147483651 } else { [uint32]2147483648 }
        $held = [BarBox.Power]::SetThreadExecutionState($flags) -ne 0
        $saver = (Get-ItemProperty -LiteralPath 'HKCU:\Control Panel\Desktop' -ErrorAction SilentlyContinue).ScreenSaveActive
        # SPI_SETSCREENSAVEACTIVE, without writing it to the user's settings.
        if ($saver -eq '1') { [void][BarBox.Power]::SystemParametersInfo(17, [uint32]$(if ($On) { 0 } else { 1 }), [IntPtr]::Zero, 0) }
        return $held
    } catch { return $false }
}

# Puts a window on the TV it belongs to, and says whether it is there now. Windows may have opened it on another.
function Test-Placement {
    param([IntPtr]$Window, [string]$Screen, [string]$Place, [bool]$Move)
    if ([System.Windows.Forms.Screen]::FromHandle($Window).DeviceName -eq $Screen) { return $true }
    if ($Move -and ('BarBox.Power' -as [type])) {
        $at = @($Place.Split(',') | ForEach-Object { [int]$_ })
        # SWP_NOZORDER (4) and SWP_NOACTIVATE (16).
        [void][BarBox.Power]::SetWindowPos($Window, [IntPtr]::Zero, $at[0], $at[1], $at[2], $at[3], 20)
    }
    return $false
}

# Where a window is, as "x,y,width,height". A minimized one is far outside every screen.
function Get-WindowPlace {
    param([IntPtr]$Window)
    if (-not ('BarBox.Power' -as [type])) { return '' }
    $edges = New-Object BarBox.Power+Edges
    if (-not [BarBox.Power]::GetWindowRect($Window, [ref]$edges)) { return '' }
    return "$($edges.Left),$($edges.Top),$($edges.Right - $edges.Left),$($edges.Bottom - $edges.Top)"
}

# Puts BarBox in front of the taskbar and of other windows, and says whether it is there now. Windows lets a program that
# nobody has clicked on open its window behind the others, which is what happens when BarBox comes back after a crash.
function Test-InFront {
    param([IntPtr]$Window, [int]$ProcessId)
    if (-not ('BarBox.Power' -as [type])) { return $true }
    if ([BarBox.Power]::GetForegroundWindow() -eq $Window) { return $true }
    # HWND_TOPMOST (-1) and straight back with HWND_NOTOPMOST (-2) lifts it over the others without keeping it there.
    # SWP_NOSIZE (1), SWP_NOMOVE (2) and SWP_NOACTIVATE (16).
    foreach ($layer in @(-1, -2)) { [void][BarBox.Power]::SetWindowPos($Window, [IntPtr]$layer, 0, 0, 0, 0, 19) }
    [void](New-Object -ComObject WScript.Shell).AppActivate($ProcessId)
    return $false
}

# Whether BarBox can be reached at all: a connection to its address, given two seconds.
function Test-Online {
    param([string]$Address)
    $client = New-Object System.Net.Sockets.TcpClient
    try {
        $uri = [Uri]$Address
        $asked = $client.BeginConnect($uri.Host, $uri.Port, $null, $null)
        if (-not $asked.AsyncWaitHandle.WaitOne(2000)) { return $false }
        $client.EndConnect($asked)
        return $true
    } catch { return $false } finally { $client.Close() }
}

# ---- Only in the player ---------------------------------------------------------------------------------------------

function Start-Player {
    $folder = (Get-Places).Folder
    $settings = Read-Settings
    if (-not $settings) { Write-Text 'BarBox TV er ikke sat op her.' 'BarBox TV is not set up here.'; return }
    # One player at a time, however it was started.
    $mutex = New-Object System.Threading.Mutex($false, 'Local\BarBoxTV')
    try { $mine = $mutex.WaitOne(0) } catch [System.Threading.AbandonedMutexException] { $mine = $true }
    if (-not $mine) { return }
    $stop = Join-Path $folder 'stop'
    Remove-Item -LiteralPath $stop -Force -ErrorAction SilentlyContinue
    $log = Get-Item -LiteralPath (Join-Path $folder 'log.txt') -ErrorAction SilentlyContinue
    if ($log -and $log.Length -gt 100000) { Remove-Item -LiteralPath $log.FullName -Force -ErrorAction SilentlyContinue }

    $browser = [string]$settings.browser
    if (-not (Test-Path -LiteralPath $browser)) { $browser = Find-Browser }
    if (-not $browser) { Write-Note 'no browser'; $mutex.ReleaseMutex(); return }
    if (-not (Set-Awake $true)) { Write-Note 'Windows does not let this program keep the computer awake' }

    $tvs = @(foreach ($tv in @($settings.tvs)) {
        @{
            Number = [int]$tv.number; Screen = [string]$tv.screen; Folder = (Get-ProfileFolder $browser ([int]$tv.number))
            Process = $null; Place = ''; Opened = $null; NextTry = [datetime]::MinValue
            ClosedBefore = $false; Failures = 0; Moves = 0; SeenWindow = $false; NoWindow = 0
            Looks = 0; Pushes = 0; Lifts = 0; SeenFull = $false; NotFull = 0; Offline = $false
        }
    })
    Write-Note ('started, TVs: ' + $tvs.Count)
    try {
        $out = $false
        while (-not $out -and -not (Test-Path -LiteralPath $stop)) {
            $screens = @(Get-Screens)
            foreach ($tv in $tvs) { if (Update-Tv $tv $screens $browser ([string]$settings.address)) { $out = $true } }
            Start-Sleep -Seconds 1
        }
    } finally {
        foreach ($tv in $tvs) { Stop-Browser $tv.Folder }
        [void](Set-Awake $false)
        Write-Note 'stopped'
        Remove-Item -LiteralPath $stop -Force -ErrorAction SilentlyContinue
        $mutex.ReleaseMutex()
    }
}

# Looks at one TV and does what it needs. True when somebody has closed it twice and wants out.
function Update-Tv {
    param([hashtable]$Tv, [object[]]$Screens, [string]$Browser, [string]$Address)
    $place = ''
    if ($Tv.Screen) { $place = [string]($Screens | Where-Object { $_.Name -eq $Tv.Screen } | Select-Object -First 1).Place }

    if ($null -eq $Tv.Process) {
        if ((Get-Date) -lt $Tv.NextTry) { return $false }
        # A TV that is off has no screen. Opening anyway would cover another TV.
        if ($Tv.Screen -and -not $place) { return $false }
        Stop-Browser $Tv.Folder
        [void](New-Item -ItemType Directory -Force -Path $Tv.Folder)
        Reset-CrashMark $Tv.Folder
        $start = New-Object System.Diagnostics.ProcessStartInfo
        $start.FileName = $Browser
        $start.Arguments = Join-Arguments (Get-BrowserArguments $Browser $Tv.Folder $place $Address)
        $start.UseShellExecute = $false
        # Chrome tries again by itself when it opened before the network was there. Edge stays on its error page.
        $Tv.Offline = (Get-BrowserKind $Browser) -eq 'edge' -and -not (Test-Online $Address)
        $Tv.Opened = Get-Date
        $Tv.Place = $place; $Tv.Moves = 0; $Tv.SeenWindow = $false; $Tv.NoWindow = 0; $Tv.Looks = 0; $Tv.Pushes = 0
        $Tv.Lifts = 0; $Tv.SeenFull = $false; $Tv.NotFull = 0
        try { $Tv.Process = [System.Diagnostics.Process]::Start($start) }
        catch { Write-Note ('TV ' + $Tv.Number + ': the browser did not start'); $Tv.NextTry = (Get-Date).AddSeconds(30) }
        return $false
    }

    $code = $null
    if ($Tv.Process.HasExited) {
        # A browser that has just been updated starts itself again: then it is that one to look after.
        $next = Get-ProfileProcess $Tv.Folder | Select-Object -First 1
        if ($next) {
            $taken = Get-Process -Id $next.ProcessId -ErrorAction SilentlyContinue
            # Reading the handle now is what lets its exit code be read later.
            if ($taken) { try { [void]$taken.Handle; $Tv.Process = $taken; return $false } catch { } }
        }
        $code = $Tv.Process.ExitCode
        if ($null -eq $code) { $code = 1 }
    } else {
        if ($Tv.Screen) {
            # Two looks in a row, because a TV that is turned on may flicker between sizes.
            if ($place -eq $Tv.Place) { $Tv.Moves = 0 } else { $Tv.Moves = $Tv.Moves + 1 }
            if ($Tv.Moves -ge 2) {
                Write-Note ('TV ' + $Tv.Number + ': its screen changed')
                Stop-Browser $Tv.Folder
                $Tv.Process = $null; $Tv.NextTry = [datetime]::MinValue; $Tv.ClosedBefore = $false
                return $false
            }
        }
        if ($Tv.Offline -and (Test-Online $Address)) {
            Write-Note ('TV ' + $Tv.Number + ': the network is there now, opened again')
            Stop-Browser $Tv.Folder
            $Tv.Process = $null; $Tv.NextTry = [datetime]::MinValue; $Tv.ClosedBefore = $false
            return $false
        }
        # Edge can go on in the background with no window. For somebody looking at the TV it is closed.
        $Tv.Process.Refresh()
        if ($Tv.Process.MainWindowHandle -ne [IntPtr]::Zero) {
            $Tv.SeenWindow = $true
            $Tv.NoWindow = 0
            $Tv.Looks = $Tv.Looks + 1
            $window = $Tv.Process.MainWindowHandle
            $at = Get-WindowPlace $window
            $shown = [System.Windows.Forms.Screen]::FromHandle($window).Bounds
            # Lifted in front once each time it has opened, and then left where people put it.
            if ($Tv.Looks -ge 2 -and $Tv.Lifts -lt 8) {
                if (Test-InFront $window $Tv.Process.Id) { $Tv.Lifts = 8 } else { $Tv.Lifts = $Tv.Lifts + 1 }
            }
            if ($at -eq "$($shown.X),$($shown.Y),$($shown.Width),$($shown.Height)") { $Tv.SeenFull = $true; $Tv.NotFull = 0 }
            elseif ($Tv.SeenFull) {
                # Minimized, or out of full screen, which Edge does when somebody holds Esc or presses F11. A minute is
                # enough for somebody who is doing something on the computer.
                $Tv.NotFull = $Tv.NotFull + 1
                if ($Tv.NotFull -ge 60) {
                    Write-Note ('TV ' + $Tv.Number + ': not in full screen for a minute, opened again')
                    Stop-Browser $Tv.Folder
                    $Tv.Process = $null; $Tv.NextTry = [datetime]::MinValue; $Tv.ClosedBefore = $false
                }
                return $false
            }
            # Looked at every 3 seconds, so a window on its way to full screen is left in peace, and moved three times
            # at most, so a Windows that wants it otherwise is not fought with.
            if ($Tv.Screen -and $Tv.Moves -eq 0 -and $Tv.Looks % 3 -eq 0 -and $Tv.Pushes -le 3) {
                if (Test-Placement $window $Tv.Screen $place ($Tv.Pushes -lt 3)) { $Tv.Pushes = 0 }
                else {
                    $Tv.Pushes = $Tv.Pushes + 1
                    if ($Tv.Pushes -eq 4) { Write-Note ('TV ' + $Tv.Number + ': Windows keeps BarBox on another screen') }
                    else { Write-Note ('TV ' + $Tv.Number + ': was on another screen, moved') }
                }
            }
            return $false
        }
        if (-not $Tv.SeenWindow) { return $false }
        $Tv.NoWindow = $Tv.NoWindow + 1
        if ($Tv.NoWindow -lt 5) { return $false }
        Stop-Browser $Tv.Folder
        $code = 0
    }

    $lived = ((Get-Date) - $Tv.Opened).TotalSeconds
    Write-Note ('TV ' + $Tv.Number + ': closed after ' + [int]$lived + ' s, code ' + $code)
    $step = Get-NextStep $code $lived $Tv.ClosedBefore $Tv.Failures
    $Tv.Process = $null
    $Tv.ClosedBefore = $step.ClosedBefore
    $Tv.Failures = $step.Failures
    $Tv.NextTry = (Get-Date).AddSeconds($step.Wait)
    return $step.Stop
}

# Closes BarBox until the next sign-in, and waits until it is closed.
function Stop-Player {
    $folder = (Get-Places).Folder
    if (-not (Test-Path -LiteralPath $folder)) { return }
    $mutex = New-Object System.Threading.Mutex($false, 'Local\BarBoxTV')
    try { $free = $mutex.WaitOne(0) } catch [System.Threading.AbandonedMutexException] { $free = $true }
    if (-not $free) {
        [void](New-Item -ItemType File -Force -Path (Join-Path $folder 'stop'))
        try { $free = $mutex.WaitOne(45000) } catch [System.Threading.AbandonedMutexException] { $free = $true }
        if (-not $free) {
            $player = [regex]::Escape((Join-Path $folder 'player.ps1'))
            Get-CimInstance -ClassName Win32_Process -Filter "Name='powershell.exe'" -ErrorAction SilentlyContinue |
                Where-Object { $_.ProcessId -ne $PID -and $_.CommandLine -and $_.CommandLine -match $player } |
                ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
        }
    }
    if ($free) { $mutex.ReleaseMutex() }
    # Whatever a player that was itself ended by force has left behind.
    $profiles = Join-Path $folder 'profiles'
    if (Test-Path -LiteralPath $profiles) { Get-ChildItem -LiteralPath $profiles -Directory | ForEach-Object { Stop-Browser $_.FullName } }
}

# Every shortcut this program makes, in either language.
function Get-Shortcuts {
    $places = Get-Places
    return @(
        (Join-Path $places.Startup 'BarBox TV.lnk'), (Join-Path $places.Programs 'BarBox TV.lnk'), (Join-Path $places.Desktop 'BarBox TV.lnk'),
        (Join-Path $places.Programs 'Remove BarBox TV.lnk'), (Join-Path $places.Programs 'Fjern BarBox TV.lnk')
    )
}

function Invoke-Remove {
    param([bool]$Ask)
    $folder = (Get-Places).Folder
    $shortcuts = @(Get-Shortcuts | Where-Object { Test-Path -LiteralPath $_ })
    if (-not (Test-Path -LiteralPath $folder) -and $shortcuts.Count -eq 0) {
        Write-Text 'BarBox TV er ikke p{aa} denne computer. Der er ikke {ae}ndret noget.' 'BarBox TV is not on this computer. Nothing was changed.'
        return
    }
    if ($Ask) {
        $answer = Read-Host (Get-Text 'Fjern BarBox TV fra denne computer? Fjernsynene skal have en ny kode, hvis I vil bruge den igen. (j/n)' 'Remove BarBox TV from this computer? The TVs need a new code if you want to use it again. (y/n)')
        if ($answer -notmatch '^\s*[jy]') { Write-Text 'Der er ikke {ae}ndret noget.' 'Nothing was changed.'; return }
    }
    Stop-Player
    foreach ($shortcut in $shortcuts) { Remove-Item -LiteralPath $shortcut -Force -ErrorAction SilentlyContinue }
    # The browser may hold a file for a moment after it has closed.
    for ($try = 0; $try -lt 10 -and (Test-Path -LiteralPath $folder); $try++) {
        Remove-Item -LiteralPath $folder -Recurse -Force -ErrorAction SilentlyContinue
        if (Test-Path -LiteralPath $folder) { Start-Sleep -Seconds 1 }
    }
    if (Test-Path -LiteralPath $folder) {
        Write-Text "BarBox TV starter ikke mere, men mappen kunne ikke slettes helt. Genstart computeren, og slet $folder" "BarBox TV no longer starts, but its folder could not be deleted completely. Restart the computer and delete $folder"
        return
    }
    Write-Text 'BarBox TV er fjernet. Fjern ogs{aa} fjernsynene under Sk{ae}rme i BarBox.' 'BarBox TV is removed. Remove the TVs under Screens in BarBox too.'
}

# ---- Only in the set-up ---------------------------------------------------------------------------------------------

# player.ps1 is made of the functions above, so there is one copy of each to keep right.
function Get-PlayerScript {
    $names = @(
        'Get-Text', 'Write-Text', 'Get-Places', 'Write-Note', 'Get-BrowserKind', 'Get-BrowserName', 'Find-Browser', 'Get-ProfileFolder',
        'Get-BrowserArguments', 'Join-Arguments', 'Get-Screens', 'Read-Settings', 'Get-ProfileProcess', 'Stop-Browser', 'Reset-CrashMark',
        'Get-CleanPreferences', 'Get-NextStep', 'Set-Awake', 'Test-Placement', 'Get-WindowPlace', 'Test-InFront', 'Test-Online', 'Start-Player', 'Update-Tv', 'Stop-Player', 'Get-Shortcuts', 'Invoke-Remove'
    )
    $parts = @(
        '# BarBox TV: keeps BarBox open on this computer''s TVs. Written by windows.ps1; set up again to change it.',
        'param([ValidateSet(''Start'', ''Stop'', ''Remove'', ''Check'')][string]$Do = ''Start'')'
    )
    foreach ($name in $names) { $parts += "function $name {" + (Get-Command -Name $name -CommandType Function).Definition + '}' }
    $parts += @'
switch ($Do) {
    'Start' { Start-Player }
    'Stop' { Stop-Player }
    'Remove' { Invoke-Remove $true; [void](Read-Host (Get-Text 'Tryk Enter for at lukke' 'Press Enter to close')) }
    'Check' { if (Set-Awake $true) { 'awake' } else { 'sleeps' }; [void](Set-Awake $false) }
}
'@
    return ($parts -join "`r`n`r`n") + "`r`n"
}

function Get-PowerShellPath { return Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe' }

# RemoteSigned, for this one program and nothing else: it lets a file written on this computer run. The computer's own
# setting is not touched, and a company's policy still wins.
function Get-PlayerArguments {
    param([string]$Do, [bool]$Hidden)
    $window = if ($Hidden) { '-WindowStyle Hidden ' } else { '' }
    return '-NoProfile -ExecutionPolicy RemoteSigned ' + $window + '-File "' + (Join-Path (Get-Places).Folder 'player.ps1') + '" -Do ' + $Do
}

function New-Shortcut {
    param([string]$Path, [string]$Arguments, [string]$Icon, [bool]$Hidden)
    [void](New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Path))
    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut($Path)
    $shortcut.TargetPath = Get-PowerShellPath
    $shortcut.Arguments = $Arguments
    $shortcut.IconLocation = $Icon
    # 7 is minimized: the window that is about to hide itself does not flash on the TV first.
    $shortcut.WindowStyle = if ($Hidden) { 7 } else { 1 }
    $shortcut.Save()
}

# Gives each screen a TV number. One that had a number keeps it, and with it the code BarBox remembers.
function Get-TvNumbers {
    param([object[]]$Old, [string[]]$Chosen)
    $had = @{}
    $lone = 0
    foreach ($tv in @($Old)) {
        if ($null -eq $tv) { continue }
        if ($tv.screen) { $had[[string]$tv.screen] = [int]$tv.number } else { $lone = [int]$tv.number }
    }
    $used = @()
    foreach ($name in $Chosen) { if ($had.ContainsKey($name)) { $used += $had[$name] } }
    $list = @(foreach ($name in $Chosen) {
        if ($had.ContainsKey($name)) { $number = $had[$name] }
        else {
            if ($lone -gt 0 -and $used -notcontains $lone) { $number = $lone }
            else { $number = 1; while ($used -contains $number) { $number++ } }
            $used += $number
        }
        [pscustomobject]@{ number = $number; screen = $name }
    })
    return @($list | Sort-Object -Property number)
}

# A question in the middle of one screen, so nobody has to work out which screen has which number.
function Show-ScreenQuestion {
    param([string]$Place)
    if ($env:BARBOX_TV_TEST_FOLDER) { return $true }
    $at = @($Place.Split(',') | ForEach-Object { [int]$_ })
    $form = New-Object System.Windows.Forms.Form
    try {
        $form.Text = 'BarBox TV'
        $form.FormBorderStyle = 'FixedDialog'
        $form.ControlBox = $false
        $form.TopMost = $true
        $form.StartPosition = 'Manual'
        $form.ClientSize = New-Object System.Drawing.Size(620, 260)
        $form.Location = New-Object System.Drawing.Point(($at[0] + [int](($at[2] - 620) / 2)), ($at[1] + [int](($at[3] - 260) / 2)))
        $label = New-Object System.Windows.Forms.Label
        $label.Text = Get-Text 'Skal BarBox v{ae}re p{aa} denne sk{ae}rm?' 'Should BarBox be on this screen?'
        $label.Font = New-Object System.Drawing.Font('Segoe UI', 22)
        $label.TextAlign = 'MiddleCenter'
        $label.SetBounds(10, 20, 600, 120)
        $yes = New-Object System.Windows.Forms.Button
        $yes.Text = Get-Text '&Ja' '&Yes'
        $yes.DialogResult = 'Yes'
        $yes.SetBounds(100, 160, 190, 64)
        $no = New-Object System.Windows.Forms.Button
        $no.Text = Get-Text '&Nej' '&No'
        $no.DialogResult = 'No'
        $no.SetBounds(330, 160, 190, 64)
        foreach ($button in @($yes, $no)) { $button.Font = New-Object System.Drawing.Font('Segoe UI', 18) }
        $form.Controls.AddRange(@($label, $yes, $no))
        $form.AcceptButton = $yes
        $form.CancelButton = $no
        $form.Add_Shown({ $this.Activate() })
        return $form.ShowDialog() -eq [System.Windows.Forms.DialogResult]::Yes
    } finally { $form.Dispose() }
}

# The TVs to use: a lone screen has no name, so BarBox opens wherever Windows puts it. Nothing when none was chosen.
function Select-Tvs {
    param([object[]]$Screens, [object[]]$Old, [scriptblock]$Ask)
    if (@($Screens).Count -lt 2) {
        $number = if (@($Old | Where-Object { $_ }).Count -eq 1) { [int]@($Old)[0].number } else { 1 }
        return @([pscustomobject]@{ number = $number; screen = '' })
    }
    $chosen = @(foreach ($screen in $Screens) { if (& $Ask $screen.Place) { $screen.Name } })
    if ($chosen.Count -eq 0) { return @() }
    return @(Get-TvNumbers $Old $chosen)
}

function Test-Administrator {
    $me = [Security.Principal.WindowsIdentity]::GetCurrent()
    return (New-Object Security.Principal.WindowsPrincipal $me).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Write-Summary {
    param([object[]]$Tvs, [string]$Browser, [bool]$Awake)
    $name = Get-BrowserName $Browser
    $count = @($Tvs).Count
    Write-Host ''
    Write-Text 'Det er gjort' 'Done'
    if ($count -eq 1) { Write-Text "- BarBox {aa}bner p{aa} fjernsynet i fuld sk{ae}rm med $name." "- BarBox opens on the TV in full screen with $name." }
    else { Write-Text "- BarBox {aa}bner p{aa} $count fjernsyn i fuld sk{ae}rm med $name. Hvert fjernsyn husker sin egen kode." "- BarBox opens on $count TVs in full screen with $name. Each TV remembers its own code." }
    Write-Text "- Den {aa}bner selv, n{aa}r Windows-brugeren $env:USERNAME er logget ind, og kommer igen, hvis den lukker." "- It opens by itself when the Windows user $env:USERNAME has signed in, and comes back if it closes."
    if ($Awake) { Write-Text '- Sk{ae}rm og computer holdes v{aa}gne, s{aa} l{ae}nge BarBox er {aa}ben. Str{oe}mindstillingerne er ikke {ae}ndret.' '- Screen and computer are kept awake while BarBox is open. Your power settings were not changed.' }
    Write-Host ''
    Write-Text 'Det skal I selv g{oe}re' 'Left for you'
    Write-Text '1. F{oe}rste gang viser hvert fjernsyn en kode. Godkend den med jeres telefon.' '1. The first time, each TV shows a code. Approve it with your phone.'
    Write-Text '2. Lad Windows logge ind selv med Microsofts eget v{ae}rkt{oe}j Autologon. Hav ikke andet liggende p{aa} computeren.' '2. Let Windows sign in by itself with Microsoft''s own tool, Autologon. Keep nothing else on the computer.'
    Write-Host '   https://learn.microsoft.com/sysinternals/downloads/autologon'
    Write-Text '3. Lad computeren t{ae}nde, n{aa}r str{oe}mmen kommer: i BIOS, ofte "Restore on AC Power Loss" = Power On.' '3. Let the computer start when the power comes back: in the BIOS, often "Restore on AC Power Loss" = Power On.'
    Write-Text '4. V{ae}lg den tid, I har {aa}bent, under Indstillinger, Windows Update, Aktive timer. Opdateringer er stadig sl{aa}et til.' '4. Set your opening hours under Settings, Windows Update, Active hours. Updates are still on.'
    if (-not $Awake) { Write-Text '5. S{ae}t sk{ae}rm og slumretilstand til Aldrig under Indstillinger, System, Str{oe}m. Det kunne vi ikke klare herfra.' '5. Set screen and sleep to Never under Settings, System, Power. We could not do that from here.' }
    Write-Host ''
    Write-Text 'S{aa}dan lukker personalet BarBox' 'How staff close BarBox'
    Write-Text 'Tryk Alt+F4. BarBox kommer igen. Tryk Alt+F4 {ee}n gang til inden for 20 sekunder, s{aa} bliver den lukket.' 'Press Alt+F4. BarBox comes back. Press Alt+F4 once more within 20 seconds, and it stays closed.'
    Write-Text '{AA}bn den igen med BarBox TV p{aa} skrivebordet. Fjern det hele med Fjern BarBox TV i Start-menuen.' 'Open it again with BarBox TV on the desktop. Remove everything with Remove BarBox TV in the Start menu.'
    Write-Host ''
}

function Invoke-Setup {
    Write-Host ''
    Write-Text 'BarBox p{aa} jeres fjernsyn' 'BarBox on your TVs'
    Write-Host ''
    $browser = Find-Browser
    if (-not $browser) {
        Write-Text 'Der er ingen browser, som BarBox kan bruge. Der er ikke {ae}ndret noget.' 'There is no browser here that BarBox can use. Nothing was changed.'
        Write-Text 'Hent Google Chrome p{aa} https://www.google.com/chrome/ og k{oe}r linjen igen.' 'Get Google Chrome from https://www.google.com/chrome/ and run the line again.'
        return
    }
    $elevated = Test-Administrator
    if ($elevated) {
        Write-Text "Du beh{oe}ver ikke v{ae}re administrator. BarBox bliver sat op for Windows-brugeren $env:USERNAME." "You do not need to be an administrator. BarBox is set up for the Windows user $env:USERNAME."
        Write-Text 'Er det en anden, der logger ind ved fjernsynet, s{aa} luk vinduet, og {aa}bn PowerShell som den bruger.' 'If somebody else signs in at the TV, close this window and open PowerShell as that user.'
        Write-Host ''
    }

    $places = Get-Places
    $before = Read-Settings
    $old = if ($before) { @($before.tvs) } else { @() }
    $screens = @(Get-Screens)
    if ($screens.Count -gt 1) {
        Write-Text "Der er $($screens.Count) sk{ae}rme. Hver sk{ae}rm sp{oe}rger nu efter tur, om BarBox skal v{ae}re p{aa} den. Svar p{aa} sk{ae}rmen." "There are $($screens.Count) screens. Each one now asks in turn whether BarBox should be on it. Answer on the screen."
        Write-Text 'Er der et sp{oe}rgsm{aa}l, I ikke kan se, s{aa} tryk Esc. Det er et nej.' 'If there is a question you cannot see, press Esc. That is a no.'
    }
    Add-Type -AssemblyName System.Drawing
    $tvs = @(Select-Tvs $screens $old { param($Place) Show-ScreenQuestion $Place })
    if ($tvs.Count -eq 0) { Write-Text 'I valgte ingen sk{ae}rm. Der er ikke {ae}ndret noget.' 'You chose no screen. Nothing was changed.'; return }

    # A player that is already running must not have its files changed under it.
    Stop-Player
    [void](New-Item -ItemType Directory -Force -Path $places.Folder)
    Set-Content -LiteralPath (Join-Path $places.Folder 'player.ps1') -Value (Get-PlayerScript) -Encoding ASCII -NoNewline
    $address = if ($env:BARBOX_TV_ADDRESS) { $env:BARBOX_TV_ADDRESS } else { 'https://tv.barbox.dk/' }
    $settings = [pscustomobject]@{ browser = $browser; address = $address; tvs = @($tvs) }
    Set-Content -LiteralPath (Join-Path $places.Folder 'settings.json') -Value (ConvertTo-Json -InputObject $settings -Depth 4) -Encoding UTF8

    # Run once for real, the way it will be at sign-in: a company's policy may refuse it, and then nobody should think
    # that it works.
    $answer = Test-Player
    if ($answer -ne 'awake' -and $answer -ne 'sleeps') {
        Write-Text 'Denne computer lader ikke vores program k{oe}re. Det er ofte et firmas regler. Vi har fjernet det igen.' 'This computer does not let our program run. That is often a company''s rules. We have removed it again.'
        Write-Text 'Brug en computer, I selv bestemmer over, eller lav genvejen med h{aa}nden: https://barbox.dk/' 'Use a computer you decide over yourselves, or make the shortcut by hand: https://barbox.dk/'
        Invoke-Remove $false
        return
    }

    $icon = "$browser,0"
    foreach ($shortcut in Get-Shortcuts) { Remove-Item -LiteralPath $shortcut -Force -ErrorAction SilentlyContinue }
    $start = Get-PlayerArguments 'Start' $true
    foreach ($folder in @($places.Startup, $places.Programs, $places.Desktop)) { New-Shortcut (Join-Path $folder 'BarBox TV.lnk') $start $icon $true }
    New-Shortcut (Join-Path $places.Programs (Get-Text 'Fjern BarBox TV.lnk' 'Remove BarBox TV.lnk')) (Get-PlayerArguments 'Remove' $false) $icon $false

    Write-Summary $tvs $browser ($answer -eq 'awake')
    if ($env:BARBOX_TV_TEST_FOLDER) { return }
    [void](Read-Host (Get-Text 'Tryk Enter for at {aa}bne BarBox nu' 'Press Enter to open BarBox now'))
    # Through Explorer, so BarBox runs as the person and not as an administrator, whatever this window is.
    Start-Process -FilePath (Join-Path $env:SystemRoot 'explorer.exe') -ArgumentList ('"' + (Join-Path $places.Programs 'BarBox TV.lnk') + '"')
}

function Test-Player {
    # What the program says on its error stream must not end the set-up.
    $ErrorActionPreference = 'Continue'
    $folder = (Get-Places).Folder
    return [string](& (Get-PowerShellPath) -NoProfile -ExecutionPolicy RemoteSigned -File (Join-Path $folder 'player.ps1') -Do Check 2>$null | Select-Object -Last 1)
}

function Start-BarBoxTv {
    param([bool]$Remove)
    # Only in here, so nothing of the person's own PowerShell window is changed.
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    if ($env:OS -ne 'Windows_NT') { Write-Host 'This is for Windows. On Linux: curl -fsSL https://tv.barbox.dk/linux | sh'; return }
    if ($PSVersionTable.PSVersion.Major -lt 5) { Write-Text 'BarBox TV skal bruge Windows 10 eller 11.' 'BarBox TV needs Windows 10 or 11.'; return }
    try {
        # The line people paste says what it does, so it does not ask; the shortcut in the Start menu does.
        if ($Remove) { Invoke-Remove $false } else { Invoke-Setup }
    } catch {
        Write-Host ''
        Write-Text 'Noget gik galt, og BarBox TV er m{aa}ske kun halvt sat op. K{oe}r linjen igen, eller send os teksten her:' 'Something went wrong, and BarBox TV may be only half set up. Run the line again, or send us this text:'
        Write-Host $_.Exception.Message
        Write-Host ('line ' + $_.InvocationInfo.ScriptLineNumber)
    }
}

# The tests load the functions and call them one by one.
if (-not $env:BARBOX_TV_LIBRARY) { Start-BarBoxTv ([bool]$Remove) }
