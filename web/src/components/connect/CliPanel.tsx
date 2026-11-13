import { useId, useState } from 'react'
import { Link } from 'react-router'
import type { Instance } from '../../api/types'
import { Command, Step } from './parts'

/** Where the project publishes the CLI's releases; start.md and dropshelf upgrade read the same. */
const releases = 'https://github.com/dropshelf/dropshelf/releases'

/**
 * released says whether a version names a published release, by the server's rule: vX.Y.Z with an
 * optional pre-release, but not a git describe build (-g<hash>) or one with uncommitted changes.
 */
function released(version: string): boolean {
  const m = /^v\d+\.\d+\.\d+(?:-([0-9A-Za-z.-]+))?$/.exec(version)
  if (!m) return false
  const pre = m[1] ?? ''
  return !pre.includes('-g') && pre !== 'dirty' && !pre.endsWith('-dirty')
}

const link = 'font-semibold text-brand underline underline-offset-[3px]'

/**
 * unixInstall is one line for macOS and Linux that downloads this release's archive for the machine
 * and unpacks only the binary into ~/.local/bin. A download made with curl is not quarantined by
 * macOS, as a browser's is, so the binary runs as it is.
 */
function unixInstall(version: string): string {
  return `P=$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/'); mkdir -p ~/.local/bin && curl -fsSL "${releases}/download/${version}/dropshelf_${version}_$P.tar.gz" | tar -xz -C ~/.local/bin --strip-components=1 "dropshelf_${version}_$P/dropshelf"`
}

/**
 * windowsInstall is the same for Windows PowerShell, with the curl.exe and tar.exe Windows 10 and 11
 * ship: curl.exe by its full name, since curl alone is Invoke-WebRequest in Windows PowerShell 5.1,
 * and the two joined by ";", which both PowerShell versions read.
 */
function windowsInstall(version: string): string {
  const name = `dropshelf_${version}_windows_amd64`
  return `curl.exe -fsSLo dropshelf.zip ${releases}/download/${version}/${name}.zip; tar -xf dropshelf.zip --strip-components=1 ${name}/dropshelf.exe`
}

/**
 * CliPanel is the CLI choice of the Connect dialog (design 2026-11-12, agent onboarding): one line the
 * member pastes into their agent, which then reads this instance's start.md, installs the CLI and
 * signs in. Without OAuth the member makes a token and types it into their own terminal, so a token
 * never passes through the chat. The same setup by hand is one click away.
 */
export default function CliPanel({ instance }: { instance: Instance }) {
  const [byHand, setByHand] = useState(false)
  const id = useId()
  const oauth = instance.mcp.oauth
  const line = `Fetch ${instance.baseURL}/start.md with curl and follow it to set me up on dropshelf.`
  const login = `dropshelf login ${instance.baseURL}${oauth ? '' : ' --token'}`
  const paste = (
    <>
      <p>Paste this into your agent: Claude Code, Codex, or any agent that can run commands in a terminal.</p>
      <Command text={line} label="Copy the line for your agent" wrap icon />
    </>
  )
  return (
    <div className="space-y-4">
      {oauth ? (
        <ol className="space-y-4">
          <Step n={1}>{paste}</Step>
          <Step n={2}>
            <p>Approve the sign-in when your browser opens. If it does not open, your agent shows you the address to visit.</p>
          </Step>
        </ol>
      ) : (
        <ol className="space-y-4">
          <Step n={1}>
            <p>
              Create a token on the{' '}
              <Link to="/tokens" className={link}>
                Tokens
              </Link>{' '}
              page and keep it at hand. This instance signs the CLI in with a token.
            </p>
          </Step>
          <Step n={2}>{paste}</Step>
          <Step n={3}>
            <p>When your agent asks, run the login command it gives you in your own terminal and paste the token when it asks, never into the chat.</p>
          </Step>
        </ol>
      )}
      <div className="rounded-md border p-3 text-sm">
        <button type="button" aria-expanded={byHand} aria-controls={`${id}-hand`} onClick={() => setByHand(!byHand)} className="font-semibold text-brand underline-offset-[3px] hover:underline focus-ring">
          Set it up by hand instead
        </button>
        {byHand && (
          <div id={`${id}-hand`} className="mt-3 space-y-3">
            {released(instance.version) ? (
              <>
                <p>
                  On macOS or Linux, this puts <code>dropshelf</code> in <code>~/.local/bin</code>:
                </p>
                <Command text={unixInstall(instance.version)} label="Copy the macOS and Linux command" />
                <p>
                  On Windows, in PowerShell, this puts <code>dropshelf.exe</code> in the current folder:
                </p>
                <Command text={windowsInstall(instance.version)} label="Copy the Windows command" />
                <p>
                  Make sure that folder is on your PATH. For another system, download it from{' '}
                  <a href={`${releases}/tag/${instance.version}`} className={link}>
                    the {instance.version} release on GitHub
                  </a>
                  .
                </p>
              </>
            ) : (
              <p>
                This instance runs a development build: download dropshelf for your system from{' '}
                <a href={releases} className={link}>
                  the releases page on GitHub
                </a>
                , unpack it and put <code>dropshelf</code> on your PATH.
              </p>
            )}
            <p>{oauth ? 'Then sign in:' : 'Then sign in, and paste your token when it asks:'}</p>
            <Command text={login} label="Copy the login command" />
          </div>
        )}
      </div>
    </div>
  )
}
