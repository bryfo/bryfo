[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,

    [Parameter(Mandatory = $true)]
    [string]$BundleDir,

    [Parameter(Mandatory = $true)]
    [string]$Sidecar,

    [Parameter(Mandatory = $true)]
    [string]$OutDir,

    [ValidateSet("x64", "arm64")]
    [string]$Arch = "x64",

    [string]$IconPath = "",

    [switch]$SkipInstaller
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$BundleDir = (Resolve-Path -LiteralPath $BundleDir).Path
$Sidecar = (Resolve-Path -LiteralPath $Sidecar).Path

$RunnerExe = Join-Path $BundleDir "bryfo.exe"
if (-not (Test-Path -LiteralPath $RunnerExe)) {
    throw "Missing Flutter Windows runner executable: $RunnerExe"
}
if (-not (Test-Path -LiteralPath $Sidecar)) {
    throw "Missing Go local_lite sidecar executable: $Sidecar"
}

if ([string]::IsNullOrWhiteSpace($IconPath)) {
    $IconPath = Join-Path $PSScriptRoot "..\windows\runner\resources\app_icon.ico"
}
if (Test-Path -LiteralPath $IconPath) {
    $IconPath = (Resolve-Path -LiteralPath $IconPath).Path
} else {
    throw "Missing Windows application icon: $IconPath"
}

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$OutDir = (Resolve-Path -LiteralPath $OutDir).Path

$WorkDir = Join-Path ([System.IO.Path]::GetTempPath()) ("bryfo-win-pkg-" + [System.Guid]::NewGuid().ToString("N"))
$StageDir = Join-Path $WorkDir ("Bryfo-" + $Version + "-win-" + $Arch)
New-Item -ItemType Directory -Force -Path $StageDir | Out-Null

try {
    Write-Host "[package-windows] Staging Flutter bundle from $BundleDir"
    Copy-Item -Path (Join-Path $BundleDir "*") -Destination $StageDir -Recurse -Force

    # Embed Go sidecar inside bin\bryfo.exe so it never collides with Flutter's runner bryfo.exe.
    $BinDir = Join-Path $StageDir "bin"
    New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
    Copy-Item -LiteralPath $Sidecar -Destination (Join-Path $BinDir "bryfo.exe") -Force

    $PortableZip = Join-Path $OutDir ("Bryfo-" + $Version + "-win-" + $Arch + "-portable.zip")
    if (Test-Path -LiteralPath $PortableZip) {
        Remove-Item -LiteralPath $PortableZip -Force
    }
    Write-Host "[package-windows] Creating $PortableZip"
    Compress-Archive -Path $StageDir -DestinationPath $PortableZip -CompressionLevel Optimal -Force

    if (-not $SkipInstaller) {
        $IsccCmd = Get-Command "iscc" -ErrorAction SilentlyContinue
        $IsccPath = $null
        if ($null -ne $IsccCmd) {
            $IsccPath = $IsccCmd.Source
        } else {
            $Candidates = @(
                "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
                "${env:ProgramFiles}\Inno Setup 6\ISCC.exe",
                "${env:LOCALAPPDATA}\Programs\Inno Setup 6\ISCC.exe"
            )
            foreach ($Candidate in $Candidates) {
                if (-not [string]::IsNullOrWhiteSpace($Candidate) -and (Test-Path -LiteralPath $Candidate)) {
                    $IsccPath = $Candidate
                    break
                }
            }
        }

        if ($null -ne $IsccPath) {
            $SetupBaseName = "Bryfo-" + $Version + "-win-" + $Arch + "-setup"
            $ArchMode = if ($Arch -eq "arm64") { "arm64" } else { "x64compatible" }
            $IssPath = Join-Path $WorkDir "bryfo-installer.iss"

            # Inno Setup requires a numeric VersionInfoVersion (up to 4 parts) for metadata.
            $NumericVersion = ($Version -replace '-.*$', '')
            $IssContent = @"
[Setup]
AppId={{8F9E4A2C-6B1D-4E7A-9C3F-2B7D5E8A1C40}
AppName=Bryfo
AppVersion=$Version
AppVerName=Bryfo $Version
AppPublisher=Bryfo
AppPublisherURL=https://bryfo.com
AppSupportURL=https://docs.bryfo.com
DefaultDirName={autopf}\Bryfo
DefaultGroupName=Bryfo
DisableProgramGroupPage=yes
ArchitecturesInstallIn64BitMode=$ArchMode
ArchitecturesAllowed=$ArchMode
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
OutputDir=$OutDir
OutputBaseFilename=$SetupBaseName
SetupIconFile=$IconPath
UninstallDisplayIcon={app}\bryfo.exe
VersionInfoVersion=$NumericVersion
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "$StageDir\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\Bryfo"; Filename: "{app}\bryfo.exe"; IconFilename: "{app}\bryfo.exe"
Name: "{autodesktop}\Bryfo"; Filename: "{app}\bryfo.exe"; IconFilename: "{app}\bryfo.exe"; Tasks: desktopicon

[Registry]
Root: HKA; Subkey: "Software\Classes\bryfo"; ValueType: string; ValueName: ""; ValueData: "URL:Bryfo Protocol"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Classes\bryfo"; ValueType: string; ValueName: "URL Protocol"; ValueData: ""
Root: HKA; Subkey: "Software\Classes\bryfo\DefaultIcon"; ValueType: string; ValueName: ""; ValueData: "{app}\bryfo.exe,0"
Root: HKA; Subkey: "Software\Classes\bryfo\shell\open\command"; ValueType: string; ValueName: ""; ValueData: """{app}\bryfo.exe"" ""%1"""

[Run]
Filename: "{app}\bryfo.exe"; Description: "{cm:LaunchProgram,Bryfo}"; Flags: nowait postinstall skipifsilent
"@
            Set-Content -LiteralPath $IssPath -Value $IssContent -Encoding UTF8
            Write-Host "[package-windows] Compiling Inno Setup installer via $IsccPath"
            & $IsccPath $IssPath
            if ($LASTEXITCODE -ne 0) {
                throw "ISCC failed with exit code $LASTEXITCODE"
            }
        } else {
            Write-Host "[package-windows] Notice: Inno Setup (iscc) not found; skipping setup.exe installer."
        }
    }

    Write-Host "[package-windows] Done. Artifacts in ${OutDir}:"
    Get-ChildItem -LiteralPath $OutDir | Format-Table Name, Length
}
finally {
    if (Test-Path -LiteralPath $WorkDir) {
        Remove-Item -LiteralPath $WorkDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
