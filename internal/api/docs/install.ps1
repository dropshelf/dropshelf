# Installs the dropshelf CLI for {{.BaseURL}}, which runs {{.Version}}, and signs in to it.
#
#   irm {{.BaseURL}}/install.ps1 | iex
#
# The CLI comes from the project's releases ({{.Downloads}}), or from the mirror in
# DROPSHELF_DOWNLOAD_URL, and is checked against the release's SHA256SUMS before it is installed. It
# goes into DROPSHELF_INSTALL_DIR, or %LOCALAPPDATA%\Programs\dropshelf, replacing a dropshelf
# already there; nothing else on the machine is changed, the PATH included. It then moves to the
# newest patch of the instance's release line and signs in. DROPSHELF_NO_LOGIN=1 installs without
# signing in; DROPSHELF_LOGIN=1 signs in even when the session does not look interactive. It runs in
# Windows PowerShell 5.1 and in PowerShell 7. There is one Windows build, for x64: Windows 11 on Arm
# runs it, Windows 10 on Arm cannot. DROPSHELF_ALLOW_ANY_OS=1 installs it on another system anyway,
# which only tests want.

& {
	$ErrorActionPreference = 'Stop'
	$ProgressPreference = 'SilentlyContinue'
	$instance = {{ps .BaseURL}}
	$version = {{ps .Version}}

	# $IsWindows exists from PowerShell 6; Windows PowerShell 5.1, which lacks it, only runs on Windows.
	if ($PSVersionTable.PSEdition -eq 'Core' -and -not $IsWindows -and $env:DROPSHELF_ALLOW_ANY_OS -ne '1') {
		throw "dropshelf install: this script is for Windows. On macOS or Linux, run: curl -fsSL $instance/install.sh | sh"
	}
	$arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
	if ($arch -eq 'ARM64' -and [Environment]::OSVersion.Version.Build -lt 22000) {
		throw 'dropshelf install: the Windows build is for x64, which Windows on Arm runs from Windows 11; this is an older Windows.'
	}

	$base = if ($env:DROPSHELF_DOWNLOAD_URL) { $env:DROPSHELF_DOWNLOAD_URL.TrimEnd('/') } else { {{ps .Downloads}} }
	$dir = if ($env:DROPSHELF_INSTALL_DIR) { $env:DROPSHELF_INSTALL_DIR.TrimEnd('\', '/') } else { Join-Path $env:LOCALAPPDATA 'Programs\dropshelf' }
	# Windows PowerShell 5.1 may not offer TLS 1.2 by default, which GitHub requires.
	[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

	$tmp = Join-Path ([IO.Path]::GetTempPath()) ('dropshelf-' + [guid]::NewGuid())
	New-Item -ItemType Directory -Path $tmp | Out-Null
	$exe = Join-Path $dir 'dropshelf.exe'
	try {
{{- if .Released}}
		$where = "$base/download/$version"
		$archive = "dropshelf_$($version)_windows_amd64.zip"
		Invoke-WebRequest -UseBasicParsing -Uri "$where/SHA256SUMS" -OutFile (Join-Path $tmp 'SHA256SUMS')
{{- else}}
		# This instance runs a development build, which no release made: install the newest release.
		$where = "$base/latest/download"
		Invoke-WebRequest -UseBasicParsing -Uri "$where/SHA256SUMS" -OutFile (Join-Path $tmp 'SHA256SUMS')
		$archive = $null
		foreach ($line in Get-Content (Join-Path $tmp 'SHA256SUMS')) {
			if ($line -match '^[0-9a-f]{64}  (dropshelf_.*_windows_amd64\.zip)$') { $archive = $Matches[1]; break }
		}
		if (-not $archive) { throw 'dropshelf install: the newest release has no build for Windows' }
{{- end}}

		$want = $null
		foreach ($line in Get-Content (Join-Path $tmp 'SHA256SUMS')) {
			if ($line -match ('^([0-9a-f]{64})  ' + [regex]::Escape($archive) + '$')) { $want = $Matches[1]; break }
		}
		if (-not $want) { throw "dropshelf install: SHA256SUMS does not list $archive" }

		Write-Host "Downloading $archive"
		$zip = Join-Path $tmp $archive
		Invoke-WebRequest -UseBasicParsing -Uri "$where/$archive" -OutFile $zip
		$got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
		if ($got -ne $want) { throw "dropshelf install: $archive does not match its checksum in SHA256SUMS; nothing was installed" }
		Expand-Archive -Path $zip -DestinationPath $tmp

		New-Item -ItemType Directory -Force -Path $dir | Out-Null
		if (Test-Path $exe) {
			$old = try { (& $exe --version 2>$null | Select-Object -First 1) } catch { $null }
			if (-not $old) { $old = "the dropshelf in $dir" }
			Write-Host "Replacing $old"
		}
		# Copied in beside the old binary under another name, then moved over it, so an install cut
		# short leaves the old binary as it was.
		$new = Join-Path $dir '.dropshelf.new.exe'
		Copy-Item -Force -Path (Join-Path (Join-Path $tmp ($archive -replace '\.zip$', '')) 'dropshelf.exe') -Destination $new
		Move-Item -Force -Path $new -Destination $exe
		Write-Host "Installed dropshelf in $dir"
	} finally {
		Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
	}

	$found = Get-Command dropshelf -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
	if (-not $found) {
		Write-Host "$dir is not on your PATH. To add it for your user, run:"
		Write-Host "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$dir', 'User')"
	} elseif ($found.Source -ne $exe) {
		Write-Host "Note: $($found.Source) comes first on your PATH, so dropshelf runs that one, not this install. Remove it, or put $dir before it."
	}
{{- if .Released}}

	# The newest patch of the instance's line, checked against the project's signature. A refusal (no
	# signing key in this build yet, a CI run) leaves the release just installed, which works.
	& $exe upgrade --instance $instance
	if ($LASTEXITCODE -ne 0) { Write-Host "Staying on $version." }
{{- end}}
{{- if .OAuth}}
	$login = @('login', $instance)
{{- else}}
	$login = @('login', $instance, '--token')
{{- end}}
	if ($env:DROPSHELF_NO_LOGIN -ne '1' -and ($env:DROPSHELF_LOGIN -eq '1' -or ([Environment]::UserInteractive -and -not [Console]::IsInputRedirected))) {
{{- if not .OAuth}}
		Write-Host "Create a personal access token at $instance/tokens, then paste it when asked."
{{- end}}
		& $exe @login
	} else {
		Write-Host "To sign in, run: & '$exe' $($login -join ' ')"
	}
}
