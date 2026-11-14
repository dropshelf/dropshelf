import { useEffect, useRef, useState } from 'react'
import type { Drop, Instance, User, Version } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { canAdminister } from '../../lib/roles'
import Availability from './Availability'
import SharingPanel from '../drop/SharingPanel'
import VersionList from '../drop/VersionList'
import { sectionBox, sectionLabel } from './box'
import DetailsForm from '../drop/DetailsForm'
import DataSection from './DataSection'
import DeleteSection from './DeleteSection'
import OutcomeCard from '../../deploy/OutcomeCard'
import UploadRow from '../../deploy/UploadRow'

/**
 * Settings is the panel's second tab, on drops the reader can edit, in the design's order: Name and
 * description, which share one Save since they are typed; then Online availability, Who can view and
 * Versions, each acting at once (the API has one call per setting), so there is no Save bar for the
 * panel, a recorded deviation. Then Data, Address and Delete this drop (design system 1.16.0): there
 * is no footer and no second sheet.
 */
export default function Settings({ drop, me, instance, versions, onPreview, onDeleted, onRenamed, versionsAsked = false }: { drop: Drop; me: User; instance: Instance; versions: Version[]; onPreview: (v: Version) => void; onDeleted: () => void; onRenamed: (slug: string) => void; versionsAsked?: boolean }) {
  const deploy = useDeploy()
  const administer = canAdminister(drop, me)
  // This drop's upload, if one is on its way: the row while it is in flight, the outcome card after.
  const inFlight = deploy.phase.name === 'zipping' || deploy.phase.name === 'uploading' || deploy.phase.name === 'publishing'
  const next = versions.reduce((n, v) => Math.max(n, v.version), 0) + 1
  // The versions fold by default. Arriving at them (#versions, V, a draft badge) opens them: the viewer
  // says so (versionsAsked), and focusing their section does too, for a second V on the same visit.
  const [versionsOpen, setVersionsOpen] = useState(versionsAsked)
  // Adjusted during render rather than in an effect.
  const [asked, setAsked] = useState(versionsAsked)
  if (asked !== versionsAsked) {
    setAsked(versionsAsked)
    if (versionsAsked) setVersionsOpen(true)
  }
  const versionsSection = useRef<HTMLElement>(null)
  useEffect(() => {
    const el = versionsSection.current
    if (!el) return
    const opened = (e: FocusEvent) => e.target === el && setVersionsOpen(true)
    el.addEventListener('focus', opened)
    return () => el.removeEventListener('focus', opened)
  }, [])
  return (
    <div className="flex min-h-full flex-col">
      <div className="flex-1 space-y-4 p-4">
        <section data-section="name" aria-labelledby="name-heading" className="space-y-2">
          <h3 id="name-heading" className={sectionLabel}>
            Details
          </h3>
          {/* Name, address and description under one Save; key: another drop starts it afresh. */}
          <div className={sectionBox}>
            <DetailsForm key={drop.slug} drop={drop} instance={instance} onRenamed={onRenamed} />
          </div>
        </section>
        <section data-section="keep" tabIndex={-1} aria-labelledby="keep-heading" className="outline-none">
          {/* key: another drop's retention starts the control afresh, a half-picked date included. */}
          <Availability key={drop.slug} drop={drop} rules={instance.retention} owner={administer} headingId="keep-heading" />
        </section>
        <section aria-labelledby="see-heading" className="space-y-2">
          <h3 id="see-heading" className={sectionLabel}>
            Who can view
          </h3>
          <div className={sectionBox}>
            {administer ? <SharingPanel drop={drop} me={me} /> : <p className="text-sm text-muted-foreground">{drop.visibility === 'public' ? 'Public: every member can open it.' : 'Restricted: only the people the owner added can open it.'} Only the owner changes who can view it.</p>}
          </div>
        </section>
        <section ref={versionsSection} data-section="versions" tabIndex={-1} aria-labelledby="versions-heading" className="space-y-2 outline-none">
          <VersionList
            slug={drop.slug}
            liveUrl={drop.url}
            open={versionsOpen}
            onOpenChange={setVersionsOpen}
            canManage
            keepHistory={instance.deploy.keepHistory}
            keepDrafts={instance.deploy.keepDrafts}
            onPreview={onPreview}
            onNewVersion={() => deploy.chooseFolder(drop.slug, drop.currentDeploy?.id)}
            outcome={deploy.current?.slug === drop.slug ? inFlight ? <UploadRow next={next} /> : <OutcomeCard /> : undefined}
          />
        </section>
        <DataSection drop={drop} instance={instance} />
        {administer && <DeleteSection key={drop.slug} drop={drop} onDeleted={onDeleted} />}
      </div>
    </div>
  )
}
