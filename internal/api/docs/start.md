# Set up dropshelf

You are an agent setting up the dropshelf CLI, `dropshelf`, for a member of the dropshelf instance at
{{.BaseURL}}, which runs {{.Version}}. When you are done, the member's machine has `dropshelf`
installed and signed in to {{.BaseURL}}, and you can use it to publish and update their drops.

These steps need a terminal. If you cannot run commands (a chat app, for example), stop here and
tell the member to choose MCP in the dropshelf dashboard's "Connect an agent" dialog instead.

Every step uses only {{.BaseURL}} and the project's releases at {{.Downloads}}. If the
`DROPSHELF_DOWNLOAD_URL` environment variable is set, it names a mirror with the same layout: use it
in place of {{.Downloads}} everywhere below.

The first install is checked against a checksum fetched over HTTPS from the same release as the
archive. Later upgrades are checked against the project's signature as well.

## Rules

- Never skip or turn off a TLS certificate check, in curl, PowerShell or anything else. If a
  download fails because a certificate is not trusted, stop and tell the member their machine must
  trust their company's certificate authority.
- Never pipe a download into a shell, and never run downloaded text as a script.
- Never ask the member for a password or a token in the chat, and never type one for them.
- If a check fails, stop and tell the member what failed. Do not work around it.
- Do not edit the member's shell profile or system settings without asking first.

## 1. Check for the CLI

Run `dropshelf --version`. If it prints a version, the CLI is installed: go to step 4.

## 2. Install on macOS or Linux

Use these steps when `uname -s` prints `Darwin` or `Linux`.

1. Work out the platform. os: `Darwin` is `darwin`, `Linux` is `linux`. arch, from `uname -m`:
   `x86_64` and `amd64` are `amd64`; `arm64` and `aarch64` are `arm64`. For anything else, stop and
   tell the member there is no build for their machine.
{{- if .Released}}
2. The archive is `dropshelf_{{.Version}}_<os>_<arch>.tar.gz`, in
   {{.Downloads}}/download/{{.Version}}/
3. In a new temporary folder, download the archive and `SHA256SUMS` from there:

   ```
   curl -fsSLO {{.Downloads}}/download/{{.Version}}/dropshelf_{{.Version}}_<os>_<arch>.tar.gz
   curl -fsSLO {{.Downloads}}/download/{{.Version}}/SHA256SUMS
   ```
{{- else}}
2. This instance runs a development build, which has no release of its own, so use the newest
   release. Download its checksum list first, in a new temporary folder:

   ```
   curl -fsSLO {{.Downloads}}/latest/download/SHA256SUMS
   ```

   The archive's name is in the line of `SHA256SUMS` that ends in `_<os>_<arch>.tar.gz`; it has the
   form `dropshelf_<release>_<os>_<arch>.tar.gz`.
3. Download that archive from {{.Downloads}}/latest/download/ with `curl -fsSLO`.
{{- end}}
4. Check it. Take the archive's line from `SHA256SUMS` and stop if there is none:
   `grep " <archive>$" SHA256SUMS`. Then check that line with `sha256sum -c -`, or with
   `shasum -a 256 -c -` where `sha256sum` is missing:

   ```
   grep " <archive>$" SHA256SUMS | sha256sum -c -
   ```

   Stop if it does not print `OK`.
5. Install it. The binary is inside a folder named like the archive, without `.tar.gz`:

   ```
   mkdir -p ~/.local/bin
   tar -xzf <archive> -C ~/.local/bin --strip-components=1 <folder>/dropshelf
   ```

6. If `~/.local/bin` is not on the PATH, tell the member the line to add to their shell profile
   (`export PATH="$HOME/.local/bin:$PATH"`) and use `~/.local/bin/dropshelf` meanwhile.

## 3. Install on Windows

Use these steps in PowerShell, and also when `uname -s` starts with `MINGW` or `MSYS` (Git Bash on
Windows). There is one Windows build, `windows_amd64`; it runs on x64 and on Arm.
{{- if .Released}}

1. The archive is `dropshelf_{{.Version}}_windows_amd64.zip`, in
   {{.Downloads}}/download/{{.Version}}/
{{- else}}

1. This instance runs a development build: download `SHA256SUMS` from
   {{.Downloads}}/latest/download/ first, and take the archive's name from its line ending in
   `_windows_amd64.zip`. Download the archive from the same place.
{{- end}}
2. Download the archive and `SHA256SUMS` into a new temporary folder with `Invoke-WebRequest`.
3. Check it: `(Get-FileHash -Algorithm SHA256 <archive>).Hash` must equal, ignoring case, the hash
   on the archive's line of `SHA256SUMS`. Stop if it does not, or if there is no such line.
4. `Expand-Archive` it into the temporary folder, then move `dropshelf.exe` from the inner folder to
   `$env:LOCALAPPDATA\Programs\dropshelf`, creating that folder.
5. Ask the member before adding that folder to their user PATH. Meanwhile, use the full path to
   `dropshelf.exe`.

## 4. Upgrade to the newest patch
{{- if .Released}}

Bring the CLI to the newest release of this instance's line. This one checks the project's
signature:

```
dropshelf upgrade --instance {{.BaseURL}}
```

It needs no sign-in. "already" in its answer means the CLI is the newest of the line. Only a failed
signature or checksum check is a reason to stop. Any other refusal is not a failure: tell the member
what it said and go on to step 5. That covers a CLI newer than this instance's line (it may serve
another instance), a build that trusts no release signing key yet, a CLI a package manager
installed, and CI. Never add `--yes`: it would install an older CLI over the member's.
{{- else}}

Skip this step: a development build has no release line to upgrade to. Go on to step 5.
{{- end}}

## 5. Sign in
{{- if .OAuth}}

```
dropshelf login {{.BaseURL}}
```

A browser opens on {{.BaseURL}}, and the member approves the sign-in there. The command waits up to
5 minutes for them, so run it with a timeout of at least 5 minutes, or in the background. It prints a
URL: show it to the member and ask them to open it if no browser opened.

On a remote machine (over SSH, in a container or a cloud workspace) the browser cannot reach the
CLI, so use a token instead: ask the member to create one at {{.BaseURL}}/tokens, then to run
`dropshelf login {{.BaseURL}} --token` in their own terminal on that machine and paste the token when
it asks; it is not shown as they type. If `dropshelf` is not on their PATH, give them the command
with the full path to `dropshelf`. On Windows, ask them to run it in PowerShell or Windows Terminal, not Git Bash, which
shows the token as it is typed.
{{- else}}

This instance signs the CLI in with a personal access token. Ask the member to create one at
{{.BaseURL}}/tokens, then to run this in their own terminal and paste the token when it asks; it is
not shown as they type:

```
dropshelf login {{.BaseURL}} --token
```

If `dropshelf` is not on their PATH, give them the command with the full path to `dropshelf`. On Windows, ask them to run it in PowerShell or Windows Terminal, not Git Bash, which
shows the token as it is typed. Wait
for them to say it is done. The token never goes through the chat.
{{- end}}

## 6. Check it

```
dropshelf whoami --instance {{.BaseURL}}
```

It names the member and {{.BaseURL}}. If it does, tell the member dropshelf is set up.
{{- if .Connectors}}

## 7. Connect their data

This instance connects company data a drop can read, such as a database or an issue tracker's MCP
server. When `whoami` ends with a line about data sources that says some need you to connect, the
member has servers to sign in to before a page can show them that data: the line names one or two,
and `dropshelf sources` names them all and how each signs in. Name those servers to the member and
ask whether to connect them now.
It is optional: they can do it later on
{{.BaseURL}}/connections, and nothing else in the setup waits for it.

For each server they want, run:

```
dropshelf connections connect <source> --instance {{.BaseURL}}
```

It opens {{.BaseURL}}/connections on that server, where the member signs in, or pastes a token for
a server that takes one. It prints the link: show it to the member and ask them to open it in a
browser signed in to {{.BaseURL}}, which works from their own computer when this machine has no
browser. Do not wait on it; the member says when they are done. A member who would rather give a
token in the terminal runs `dropshelf connections connect <source> --token` there themselves.
Never ask for the token in the chat.

`dropshelf sources` then shows what they are connected to.
{{- end}}

## {{if .Connectors}}8{{else}}7{{end}}. Install the CLI's skill for yourself

The CLI carries a skill, `dropshelf-cli`, that teaches you how to work on drops with it. Install it
for the agent you are, naming yourself as one of `claude-code`, `codex`, `cursor` or `opencode`:

```
dropshelf skills install --yes --agent <you>
```

A skill installed mid-session is often only loaded in the next one, so also read it now:

```
dropshelf skills show
```

If you are another agent, skip the install and read `dropshelf skills show`.

## {{if .Connectors}}9{{else}}8{{end}}. Next

To learn how to use it, read `dropshelf --help`, then `dropshelf types` and `dropshelf guide <type>`
for the kind of drop you are making, and {{.BaseURL}}/docs/agents.md. For a page that knows its
visitor or stores data, read `dropshelf skills show platform-patterns` first; `dropshelf guide platform`
is the full reference. People's feedback on a drop is in
`dropshelf comments`, and `dropshelf share` shows and changes who can open it.
