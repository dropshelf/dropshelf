# Installs the dropshelf CLI for {{.BaseURL}}, which runs {{.Version}}, and signs in to it.
#
#   irm {{.BaseURL}}/install.ps1 | iex
#
# The CLI comes from the project's releases ({{.Downloads}}), or from the mirror in
# DROPSHELF_DOWNLOAD_URL, and is checked against the release's SHA256SUMS before it is installed. It
# goes into DROPSHELF_INSTALL_DIR, or %LOCALAPPDATA%\Programs\dropshelf; nothing else on the machine
# is changed, the PATH included. DROPSHELF_NO_LOGIN=1 installs without signing in. It runs in
# Windows PowerShell 5.1 and in PowerShell 7. There is one Windows build, for x64, which Windows on
# Arm runs too.

& {
	$ErrorActionPreference = 'Stop'
	$ProgressPreference = 'SilentlyContinue'
	$instance = '{{.BaseURL}}'
	$base = if ($env:DROPSHELF_DOWNLOAD_URL) { $env:DROPSHELF_DOWNLOAD_URL.TrimEnd('/') } else { '{{.Downloads}}' }
	$dir = if ($env:DROPSHELF_INSTALL_DIR) { $env:DROPSHELF_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\dropshelf' }
	# Windows PowerShell 5.1 may not offer TLS 1.2 by default, which GitHub requires.
	[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

	$tmp = Join-Path ([IO.Path]::GetTempPath()) ('dropshelf-' + [guid]::NewGuid())
	New-Item -ItemType Directory -Path $tmp | Out-Null
	try {
{{- if .Released}}
		$where = "$base/download/{{.Version}}"
		$archive = 'dropshelf_{{.Version}}_windows_amd64.zip'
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
		$exe = Join-Path $dir 'dropshelf.exe'
		Copy-Item -Force -Path (Join-Path (Join-Path $tmp ($archive -replace '\.zip$', '')) 'dropshelf.exe') -Destination $exe
		Write-Host "Installed dropshelf in $dir"
	} finally {
		Remove-Item -Recurse -Force -Path $tmp -ErrorAction SilentlyContinue
	}

	$onPath = ($env:Path -split ';') | Where-Object { $_.TrimEnd('\') -ieq $dir.TrimEnd('\') }
	$cli = if ($onPath) { 'dropshelf' } else { $exe }
	if (-not $onPath) {
		Write-Host "$dir is not on your PATH. To add it for your user, run:"
		Write-Host "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$dir', 'User')"
	}
{{- if .OAuth}}
	$login = @('login', $instance)
{{- else}}
	$login = @('login', $instance, '--token')
{{- end}}
	if ($env:DROPSHELF_NO_LOGIN -ne '1' -and [Environment]::UserInteractive -and -not [Console]::IsInputRedirected) {
{{- if not .OAuth}}
		Write-Host "Create a personal access token at $instance/tokens, then paste it when asked."
{{- end}}
		& $exe @login
	} else {
		Write-Host "To sign in, run: $cli $($login -join ' ')"
	}
}
