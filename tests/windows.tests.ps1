# Tests windows.ps1, on Windows, in a folder of its own: no shortcut, no profile and no setting of the person's own is
# touched.
#
#   powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows.tests.ps1            the logic, and one set-up
#   powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows.tests.ps1 -Browsers  and real browsers (Node)
#
# -Browsers opens Chrome and Edge in full screen for about two minutes each.
param([switch]$Browsers)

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

$root = Split-Path -Parent $PSScriptRoot
$source = Join-Path $root 'windows.ps1'
$box = Join-Path ([IO.Path]::GetTempPath()) ('barbox tv ' + [Guid]::NewGuid().ToString('N').Substring(0, 8))
[void](New-Item -ItemType Directory -Path $box)
$env:BARBOX_TV_TEST_FOLDER = $box
$env:BARBOX_TV_LIBRARY = '1'

try {
    Write-Host 'The file'
    $text = [IO.File]::ReadAllText($source)
    Test-That 'is plain ASCII, which 5.1 always reads right' (@($text.ToCharArray() | Where-Object { [int]$_ -gt 127 }).Count -eq 0)
    $problems = $null
    [void][System.Management.Automation.Language.Parser]::ParseInput($text, [ref]$null, [ref]$problems)
    Test-That 'is read without a mistake' ($problems.Count -eq 0) ([string]($problems | Select-Object -First 1))
    # As a download that broke off: either it cannot be read at all, or it only holds functions.
    $ran = @()
    for ($at = 200; $at -lt $text.Length - 60; $at += 997) {
        $errors = $null
        $tree = [System.Management.Automation.Language.Parser]::ParseInput($text.Substring(0, $at), [ref]$null, [ref]$errors)
        if ($errors.Count -eq 0 -and @($tree.EndBlock.Statements | Where-Object { $_ -isnot [System.Management.Automation.Language.FunctionDefinitionAst] }).Count -gt 0) { $ran += $at }
    }
    Test-That 'does nothing when it is cut short' ($ran.Count -eq 0) ($ran -join ' ')

    . $source

    Write-Host 'The logic'
    $folder = 'C:\Users\Bar One\AppData\Local\BarBox TV\profiles\chrome-1'
    $chrome = 'C:\Program Files\Google\Chrome\Application\chrome.exe'
    $edge = 'C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe'
    $list = Get-BrowserArguments $chrome $folder '' 'https://tv.barbox.dk/'
    Test-That 'Chrome opens as a kiosk' (($list -contains '--kiosk') -and $list[-1] -eq 'https://tv.barbox.dk/')
    Test-That 'a lone screen is not placed' (-not ($list -like '--window-position*'))
    Test-That 'a profile with a space in it is one argument' ((Join-Arguments $list) -like "`"--user-data-dir=$folder`" *")
    $list = Get-BrowserArguments $edge $folder '1920,0,1280,720' 'https://tv.barbox.dk/'
    Test-That 'Edge never gets --kiosk, which forgets the code' (($list -notcontains '--kiosk') -and ($list -contains '--start-fullscreen') -and ($list -contains '--app=https://tv.barbox.dk/'))
    Test-That 'a TV is aimed at the middle of its screen' ($list -contains '--window-position=2360,210')
    $list = Get-BrowserArguments $chrome $folder '-1920,-200,1920,1080' 'x'
    Test-That 'also left of the main screen' ($list -contains '--window-position=-1160,190')

    $step = Get-NextStep 0 60 $false 0
    Test-That 'closed once: back at once' (-not $step.Stop -and $step.Wait -le 2 -and $step.ClosedBefore)
    Test-That 'closed again within 20 seconds: stays closed' ((Get-NextStep 0 10 $true 0).Stop)
    Test-That 'closed again later: back' (-not (Get-NextStep 0 60 $true 0).Stop)
    Test-That 'a crash is not a person closing it' (-not (Get-NextStep 1 10 $true 0).Stop)
    Test-That 'gone at once is not a person closing it' (-not (Get-NextStep 0 1 $true 0).Stop)
    Test-That 'one that cannot stay open is tried less often' ((Get-NextStep 1 2 $false 0).Wait -eq 2 -and (Get-NextStep 1 2 $false 5).Wait -eq 30)

    $screens = @([pscustomobject]@{ Name = 'A'; Place = '0,0,1920,1080' }, [pscustomobject]@{ Name = 'B'; Place = '1920,0,1920,1080' }, [pscustomobject]@{ Name = 'C'; Place = '3840,0,1920,1080' })
    $lone = @(Select-Tvs @($screens[0]) $null { throw 'asked' })
    Test-That 'one screen: no question' ($lone.Count -eq 1 -and $lone[0].number -eq 1 -and $lone[0].screen -eq '')
    $two = @(Select-Tvs $screens $null { param($Place) $Place -ne '0,0,1920,1080' })
    Test-That 'three screens: the ones answered yes to' (($two | ForEach-Object { "$($_.number)$($_.screen)" }) -join ' ' -eq '1B 2C')
    Test-That 'none chosen: none' (@(Select-Tvs $screens $null { $false }).Count -eq 0)
    $again = @(Get-TvNumbers $two @('A', 'C'))
    Test-That 'a TV keeps its number, and with it its code' (($again | ForEach-Object { "$($_.number)$($_.screen)" }) -join ' ' -eq '1A 2C')
    $grown = @(Get-TvNumbers $lone @('B', 'C'))
    Test-That 'a lone TV keeps its code when a second comes' (($grown | ForEach-Object { "$($_.number)$($_.screen)" }) -join ' ' -eq '1B 2C')

    $clean = Get-CleanPreferences '{"profile":{"exit_type":"Crashed","exited_cleanly":false,"name":"x"}}'
    Test-That 'the crash mark is taken off' ($clean -eq '{"profile":{"exit_type":"Normal","exited_cleanly":true,"name":"x"}}')
    Test-That 'the Danish letters are put in' ((& { function Get-UICulture { @{ Name = 'da-DK' } }; Get-Text '{ae}{oe}{aa}{AE}{OE}{AA}' 'x' }) -ceq (-join [char[]]@(0xE6, 0xF8, 0xE5, 0xC6, 0xD8, 0xC5)))

    Write-Host 'One set-up, in a folder of its own'
    Test-That 'a browser is found' ([bool](Find-Browser))
    Test-That 'Windows lets us keep it awake' (Set-Awake $true)
    [void](Set-Awake $false)
    Test-That 'the screens are read' (@(Get-Screens).Count -ge 1 -and @(Get-Screens)[0].Place -match '^-?\d+,-?\d+,\d+,\d+$') ([string]@(Get-Screens)[0].Place)
    $policy = Get-ExecutionPolicy -List | Out-String
    Invoke-Setup
    $files = @(Get-ChildItem -LiteralPath $box -Recurse -File | ForEach-Object { $_.FullName.Substring($box.Length + 1) } | Sort-Object)
    Test-That 'it makes two files and four shortcuts' ($files.Count -eq 6 -and @($files -like '*.lnk').Count -eq 4) ($files -join ', ')
    $problems = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile((Join-Path $box 'BarBox TV\player.ps1'), [ref]$null, [ref]$problems)
    Test-That 'the player it writes is read without a mistake' ($problems.Count -eq 0) ([string]($problems | Select-Object -First 1))
    Test-That 'and runs' ((Test-Player) -eq 'awake') (Test-Player)
    Invoke-Setup
    Test-That 'a second set-up adds nothing' (@(Get-ChildItem -LiteralPath $box -Recurse -File).Count -eq 6)
    Test-That 'the execution policy is as it was' ((Get-ExecutionPolicy -List | Out-String) -eq $policy)
    Invoke-Remove $false
    Test-That '-Remove leaves nothing' (@(Get-ChildItem -LiteralPath $box -Recurse -File).Count -eq 0 -and -not (Test-Path -LiteralPath (Join-Path $box 'BarBox TV')))

    Write-Host 'The lines people paste'
    # In a PowerShell of their own, with the policy a new Windows has. Reading the file stands in for irm: both give one text.
    $env:BARBOX_TV_LIBRARY = $null
    $read = "(Get-Content -Raw -LiteralPath '$($source.Replace("'", "''"))')"
    $quiet = '-NoProfile -NonInteractive -ExecutionPolicy Restricted -Command '
    $out = Join-Path $box 'out.txt'
    $run = { param($Line) $p = Start-Process -FilePath (Get-PowerShellPath) -ArgumentList ($quiet + '"' + $Line + '"') -RedirectStandardOutput $out -Wait -PassThru -WindowStyle Hidden; $p.ExitCode }
    $code = & $run "$read | iex"
    Test-That 'irm | iex sets up' ($code -eq 0 -and (Test-Path -LiteralPath (Join-Path $box 'BarBox TV\settings.json')) -and @(Get-ChildItem -LiteralPath $box -Recurse -Filter *.lnk).Count -eq 4) (Get-Content -Raw -LiteralPath $out)
    $code = & $run "& ([scriptblock]::Create($read)) -Remove"
    Test-That '[scriptblock]::Create with -Remove removes it, without a question' ($code -eq 0 -and -not (Test-Path -LiteralPath (Join-Path $box 'BarBox TV')) -and @(Get-ChildItem -LiteralPath $box -Recurse -Filter *.lnk).Count -eq 0) (Get-Content -Raw -LiteralPath $out)
    $code = & $run "& ([scriptblock]::Create($read))"
    Test-That 'and without -Remove it sets up' ($code -eq 0 -and (Test-Path -LiteralPath (Join-Path $box 'BarBox TV\settings.json')))
    Invoke-Remove $false
    $env:BARBOX_TV_LIBRARY = '1'

    if ($Browsers) {
        $port = 18480
        foreach ($exe in @('chrome.exe', 'msedge.exe')) {
            $path = @("$env:ProgramFiles\Google\Chrome\Application\$exe", "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\$exe", "$env:ProgramFiles\Microsoft\Edge\Application\$exe") | Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
            if (-not $path) { Write-Host "$exe is not on this computer, skipped"; continue }
            Write-Host (Get-BrowserName $path)
            $port++
            $log = Join-Path $box "said-$port.log"
            $env:BARBOX_TV_ADDRESS = "http://127.0.0.1:$port/"
            function Find-Browser { $path }
            Invoke-Setup
            $server = Start-Process -FilePath node -ArgumentList "`"$(Join-Path $PSScriptRoot 'page-server.mjs')`" $port `"$log`"" -PassThru -WindowStyle Hidden
            $player = Start-Process -FilePath (Get-PowerShellPath) -ArgumentList (Get-PlayerArguments 'Start' $true) -PassThru -WindowStyle Hidden
            $said = { @(Get-Content -LiteralPath $log -ErrorAction SilentlyContinue | ForEach-Object { $_ | ConvertFrom-Json }) }
            $opened = { @(& $said | Where-Object { $_.opened }) }
            $profile1 = Get-ProfileFolder $path 1
            try {
                Test-That 'opens' (Wait-Until 60 { (& $opened).Count -ge 1 })
                Test-That 'fills the screen' (Wait-Until 20 { @(& $said | Where-Object { $_.fullScreen -and $_.place[3] -eq $_.screen[1] }).Count -ge 1 }) ([string](Get-Content -LiteralPath $log | Select-Object -Last 1))
                Test-That 'has sound without a click' (@(& $said | Where-Object { $_.sound -eq 'running' }).Count -ge 1)
                # A browser writes a new cookie down within 30 seconds.
                Start-Sleep -Seconds 35
                $before = (& $opened).Count
                [void](Get-Process -Id @(Get-ProfileProcess $profile1)[0].ProcessId).CloseMainWindow()
                Test-That 'closed: comes back' (Wait-Until 30 { (& $opened).Count -gt $before })
                Test-That 'and remembers its code' ([bool](& $opened)[-1].remembered)
                Start-Sleep -Seconds 35
                $before = (& $opened).Count
                Stop-Process -Id @(Get-ProfileProcess $profile1)[0].ProcessId -Force
                Test-That 'crashed: comes back' (Wait-Until 30 { (& $opened).Count -gt $before })
                Test-That 'and remembers its code' ([bool](& $opened)[-1].remembered)
                Start-Sleep -Seconds 25
                [void](Get-Process -Id @(Get-ProfileProcess $profile1)[0].ProcessId).CloseMainWindow()
                [void](Wait-Until 30 { @(Get-ProfileProcess $profile1).Count -eq 0 })
                [void](Wait-Until 30 { @(Get-ProfileProcess $profile1).Count -ge 1 })
                Start-Sleep -Seconds 8
                [void](Get-Process -Id @(Get-ProfileProcess $profile1)[0].ProcessId).CloseMainWindow()
                Test-That 'closed twice in a row: stays closed' ($player.WaitForExit(40000) -and @(Get-ProfileProcess $profile1).Count -eq 0)
                Invoke-Remove $false
                Test-That 'and is removed again' (-not (Test-Path -LiteralPath (Join-Path $box 'BarBox TV')))
            } finally {
                Stop-Player
                Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue
            }
        }
    }
} finally {
    Remove-Item -LiteralPath $box -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -Path Env:\BARBOX_TV_TEST_FOLDER, Env:\BARBOX_TV_LIBRARY, Env:\BARBOX_TV_ADDRESS -ErrorAction SilentlyContinue
}
Write-Host "$script:passed passed, $script:failed failed"
if ($script:failed -gt 0) { exit 1 }
