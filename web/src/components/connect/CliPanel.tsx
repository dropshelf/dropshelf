import { Check } from 'lucide-react'
import { useId, useState } from 'react'
import { Link } from 'react-router'
import type { Instance } from '../../api/types'
import { CommandBox, Note, Row, code, link, select } from './parts'

type System = 'unix' | 'windows'

/**
 * visitorSystem is the system the browser runs on, which is where a person installing by hand most
 * often wants the CLI. It only picks what the dropdown opens on: the CLI may be for another machine,
 * a server reached over SSH or WSL on Windows, so the other system stays one choice away.
 */
function visitorSystem(): System {
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } }
  const platform = nav.userAgentData?.platform || nav.platform || ''
  return /^win/i.test(platform) || /Windows/.test(nav.userAgent) ? 'windows' : 'unix'
}

/** agentLine is what the member pastes into their agent: it reads this instance's start.md and follows it. */
const agentLine = (baseURL: string) => `Set me up on dropshelf: curl ${baseURL}/start.md and follow it.`

/**
 * CliTab is the Connect dialog's first and fastest way in (design 2026-11-12, agent onboarding): one
 * line the member pastes into their agent, which installs the CLI and signs in. Without OAuth the
 * member makes a token first and types it into their own terminal, so a token never passes through
 * the chat.
 */
export function CliTab({ instance }: { instance: Instance }) {
  const oauth = instance.mcp.oauth
  const data = instance.platform?.connectors?.enabled === true
  return (
    <div className="space-y-2.5">
      {oauth ? (
        <p className="text-label text-text-muted">
          Paste into Claude Code, Codex or any agent with a terminal. <strong className="font-semibold text-text">It installs the CLI and signs you in.</strong>
        </p>
      ) : (
        <p className="text-label text-text-muted">
          Create a token on{' '}
          <Link to="/connections/tokens" className={link}>
            Connections
          </Link>{' '}
          first. Then paste this into Claude Code, Codex or any agent with a terminal.
        </p>
      )}
      <CommandBox text={agentLine(instance.baseURL)} label="Copy the line for your agent" />
      {oauth ? (
        <p className="flex items-center gap-2 text-label text-text-muted">
          <Check aria-hidden="true" className="size-4 shrink-0 text-success" />
          Your browser opens to approve. That’s it.
        </p>
      ) : (
        <Note>When your agent asks, run its login command in your own terminal and paste the token there, never into the chat.</Note>
      )}
      {/* start.md's step 7 on an instance that connects company data. */}
      {data && <Note>It also offers to connect the data sources you use, such as your issue tracker, so the pages it builds can show them.</Note>}
    </div>
  )
}

/**
 * ManualTab is the CLI installed by hand: the install line for the chosen system, then the sign-in.
 * The system is a dropdown that opens on the browser's own.
 */
export function ManualTab({ instance }: { instance: Instance }) {
  const [system, setSystem] = useState<System>(visitorSystem)
  const id = useId()
  const oauth = instance.mcp.oauth
  const install = system === 'unix' ? `curl -fsSL ${instance.baseURL}/install.sh | sh` : `irm ${instance.baseURL}/install.ps1 | iex`
  return (
    <div className="space-y-2.5">
      <Row label="System">
        <select id={`${id}-system`} aria-label="Your system" value={system} onChange={(e) => setSystem(e.target.value as System)} className={select}>
          <option value="unix">macOS and Linux</option>
          <option value="windows">Windows</option>
        </select>
      </Row>
      <Row label="Install">
        <CommandBox text={install} label="Copy the install command" shell />
      </Row>
      {system === 'windows' && (
        <Row>
          <Note>In PowerShell. Inside WSL, use the macOS and Linux line.</Note>
        </Row>
      )}
      <Row label="Sign in">
        <CommandBox text={`dropshelf login ${instance.baseURL}${oauth ? '' : ' --token'}`} label="Copy the sign-in command" shell />
      </Row>
      {!oauth && (
        <Row>
          <Note>Paste your token when it asks.</Note>
        </Row>
      )}
      {instance.platform?.connectors?.enabled === true && (
        <Row label="Data">
          <Note>
            <code className={code}>dropshelf sources</code> lists the company data a drop may read, and <code className={code}>dropshelf connections connect &lt;source&gt;</code> signs you in to one.
          </Note>
        </Row>
      )}
    </div>
  )
}
