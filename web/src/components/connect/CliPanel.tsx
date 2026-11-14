import { useId, useState } from 'react'
import { Link } from 'react-router'
import type { Instance } from '../../api/types'
import * as Tabs from '../ui/Tabs'
import { Command, Step } from './parts'

const link = 'font-semibold text-brand underline underline-offset-[3px]'

type System = 'unix' | 'windows'

/**
 * visitorSystem is the system the browser runs on, which is where a person setting up by hand most
 * often wants the CLI. It only picks the tab the setup opens on: the CLI may be for another machine,
 * a server reached over SSH or WSL on Windows, so the other tab stays one click away.
 */
function visitorSystem(): System {
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } }
  const platform = nav.userAgentData?.platform || nav.platform || ''
  return /^win/i.test(platform) || /Windows/.test(nav.userAgent) ? 'windows' : 'unix'
}

/**
 * CliPanel is the CLI choice of the Connect dialog (design 2026-11-12, agent onboarding): one line the
 * member pastes into their agent, which then reads this instance's start.md, installs the CLI and
 * signs in. Without OAuth the member makes a token and types it into their own terminal, so a token
 * never passes through the chat. The same setup by hand is one click away.
 */
export default function CliPanel({ instance }: { instance: Instance }) {
  const [byHand, setByHand] = useState(false)
  const [system, setSystem] = useState<System>(visitorSystem)
  const id = useId()
  const oauth = instance.mcp.oauth
  const line = `Fetch ${instance.baseURL}/start.md with curl and follow it to set me up on dropshelf.`
  const login = `dropshelf login ${instance.baseURL}${oauth ? '' : ' --token'}`
  const paste = (
    <>
      <p>Paste this into your agent: Claude Code, Codex, or any agent that can run commands in a terminal.</p>
      <Command text={line} label="Copy the line for your agent" wrap />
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
      <div className="rounded-card border p-3 text-sm">
        <button type="button" aria-expanded={byHand} aria-controls={`${id}-hand`} onClick={() => setByHand(!byHand)} className="font-semibold text-brand underline-offset-[3px] hover:underline focus-ring">
          Set it up by hand instead
        </button>
        {byHand && (
          <div id={`${id}-hand`} className="mt-3 space-y-3">
            <p>Run this in a terminal. It installs the CLI release for this instance, checks it and signs you in.</p>
            <Tabs.Root value={system} onValueChange={(v) => setSystem(v as System)}>
              <Tabs.List aria-label="Your system" className="px-0">
                <Tabs.Trigger value="unix">macOS and Linux</Tabs.Trigger>
                <Tabs.Trigger value="windows">Windows</Tabs.Trigger>
              </Tabs.List>
              <Tabs.Content value="unix" className="pt-3">
                <Command text={`curl -fsSL ${instance.baseURL}/install.sh | sh`} label="Copy the macOS and Linux command" />
              </Tabs.Content>
              <Tabs.Content value="windows" className="space-y-2 pt-3">
                <Command text={`irm ${instance.baseURL}/install.ps1 | iex`} label="Copy the Windows command" />
                <p className="text-muted-foreground">In PowerShell. Inside WSL, use the macOS and Linux line.</p>
              </Tabs.Content>
            </Tabs.Root>
            <p>{oauth ? 'Already installed? Sign in with:' : 'Already installed? Sign in, and paste your token when it asks:'}</p>
            <Command text={login} label="Copy the login command" />
          </div>
        )}
      </div>
    </div>
  )
}
