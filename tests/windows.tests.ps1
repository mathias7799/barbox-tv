# Tests windows.ps1, on Windows, in a folder of its own: no shortcut, no profile and no setting of the person's own is
# touched.
#
#   powershell -NoProfile -ExecutionPolicy RemoteSigned -File tests\windows.tests.ps1
#
# The real thing, with browsers and the lines people paste, is in windows-real.ps1.

$ErrorActionPreference = 'Stop'
$script:failed = 0
$script:passed = 0
function Test-That {
    param([string]$What, [bool]$Good, [string]$Seen)
    if ($Good) { $script:passed++; Write-Host "  ok     $What" }
    else { $script:failed++; Write-Host "  FAILED $What  $Seen" }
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
    # As a download that broke off: either it cannot be read at all, or nothing outside the functions calls one of them.
    # What may be left is the first letters of the word "function".
    $names = @([regex]::Matches($text, '(?m)^function ([\w-]+)') | ForEach-Object { $_.Groups[1].Value })
    $ran = @()
    foreach ($at in @(for ($n = 200; $n -lt $text.Length; $n += 997) { $n }) + @(($text.Length - 90)..($text.Length - 2))) {
        $errors = $null
        $tree = [System.Management.Automation.Language.Parser]::ParseInput($text.Substring(0, $at), [ref]$null, [ref]$errors)
        if ($errors.Count -gt 0) { continue }
        $outside = @($tree.EndBlock.Statements | Where-Object { $_ -isnot [System.Management.Automation.Language.FunctionDefinitionAst] } | ForEach-Object { $_.Extent.Text })
        if (@($outside | Where-Object { $line = $_; @($names | Where-Object { $line -match [regex]::Escape($_) }).Count -gt 0 }).Count -gt 0) { $ran += $at }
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
    Test-That 'closed once: back at once' (-not $step.Stop -and $step.Wait -le 2 -and $step.Closed)
    Test-That 'closed again just after: stays closed' ((Get-NextStep 0 10 $true 0).Stop)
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

    Write-Host 'Moving a window'
    # There is one screen on the computers this runs on, so the other TV is made up: the window has to go where it is told.
    $form = New-Object System.Windows.Forms.Form
    $form.StartPosition = 'Manual'
    $form.SetBounds(10, 10, 300, 200)
    $form.Show()
    [void](Set-Awake $false)
    $own = [System.Windows.Forms.Screen]::PrimaryScreen.DeviceName
    Test-That 'a window on its own TV is left alone' ((Test-Placement $form.Handle $own '100,120,500,400' $true) -and $form.Left -eq 10)
    Test-That 'a window on another is moved to its place' (-not (Test-Placement $form.Handle '\\.\OTHER' '100,120,500,400' $true) -and "$($form.Left),$($form.Top),$($form.Width),$($form.Height)" -eq '100,120,500,400') "$($form.Bounds)"
    Test-That 'but not for ever' (-not (Test-Placement $form.Handle '\\.\OTHER' '10,10,300,200' $false) -and $form.Left -eq 100)
    $form.Dispose()
} finally {
    Remove-Item -LiteralPath $box -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -Path Env:\BARBOX_TV_TEST_FOLDER, Env:\BARBOX_TV_LIBRARY -ErrorAction SilentlyContinue
}
Write-Host "$script:passed passed, $script:failed failed"
if ($script:failed -gt 0) { exit 1 }
