import { useState } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import type { Drop, Instance, User, Version } from '../../api/types'
import { useDeploy } from '../../hooks/useDeploy'
import { useToast } from '../../hooks/useToast'
import { canAdminister } from '../../lib/roles'
import RetentionSelector from '../RetentionSelector'
import SharingPanel from '../drop/SharingPanel'
import VersionList from '../drop/VersionList'
import Button from '../ui/Button'
import NameForm from '../drop/NameForm'
import DataSection from './DataSection'
import SettingsSheet from './SettingsSheet'
import OutcomeCard from '../../deploy/OutcomeCard'
import UploadRow from '../../deploy/UploadRow'

/**
 * Settings is the panel's second tab, on drops the reader can edit, in the design's order: Name and
 * description, which share one Save since they are typed; then Online availability, Who can view and
 * Versions, each acting at once (the API has one call per setting), so there is no Save bar for the
 * panel, a recorded deviation. The footer offers "Change address or delete…", which opens the full
 * settings sheet.
 */
export default function Settings({ drop, me, instance, versions, onPreview, onDeleted, onRenamed }: { drop: Drop; me: User; instance: Instance; versions: Version[]; onPreview: (v: Version) => void; onDeleted: () => void; onRenamed: (slug: string) => void }) {
  const retention = useUpdateRetention(drop.slug)
  const toast = useToast()
  const deploy = useDeploy()
  const [sheet, setSheet] = useState(false)
  const administer = canAdminister(drop, me)
  // This drop's upload, if one is on its way: the row while it is in flight, the outcome card after.
  const inFlight = deploy.phase.name === 'zipping' || deploy.phase.name === 'uploading' || deploy.phase.name === 'publishing'
  const next = versions.reduce((n, v) => Math.max(n, v.version), 0) + 1
  return (
    <div className="flex min-h-full flex-col">
      <div className="flex-1 space-y-6 p-4">
        <section data-section="name" aria-labelledby="name-heading" className="space-y-2">
          <h3 id="name-heading" className="text-base font-semibold">
            Name and description
          </h3>
          <NameForm key={drop.slug} drop={drop} />
        </section>
        <section data-section="keep" tabIndex={-1} aria-labelledby="keep-heading" className="space-y-2 outline-none">
          <h3 id="keep-heading" className="text-base font-semibold">
            Online availability
          </h3>
          <RetentionSelector
            value={drop.retention}
            onChange={(v) => retention.mutate(v, { onError: (e) => toast.show(detailOf(e), [], { role: 'alert' }) })}
            rules={instance.retention}
            idPrefix="viewer-keep"
            legend="Keep online for"
            note="(Counted from today)"
            variant="tiles"
          />
          {retention.isError && (
            <p role="alert" className="text-sm text-danger">
              {detailOf(retention.error)}
            </p>
          )}
        </section>
        <section aria-labelledby="see-heading" className="space-y-2">
          <h3 id="see-heading" className="text-base font-semibold">
            Who can view
          </h3>
          {administer ? <SharingPanel drop={drop} me={me} /> : <p className="text-sm text-muted-foreground">{drop.visibility === 'public' ? 'Public: every member can open it.' : 'Restricted: only the people the owner added can open it.'} Only the owner changes who can view it.</p>}
        </section>
        <section data-section="versions" tabIndex={-1} aria-labelledby="versions-heading" className="space-y-2 outline-none">
          <VersionList
            slug={drop.slug}
            canManage
            keepHistory={instance.deploy.keepHistory}
            onPreview={onPreview}
            onNewVersion={() => deploy.chooseFolder(drop.slug)}
            outcome={deploy.current?.slug === drop.slug ? inFlight ? <UploadRow next={next} /> : <OutcomeCard /> : undefined}
          />
        </section>
        <DataSection drop={drop} instance={instance} />
      </div>
      <div className="flex items-center justify-between gap-2 border-t bg-subtle px-4 py-3 text-xs text-muted-foreground">
        <Button variant="ghost" size="sm" onClick={() => setSheet(true)}>
          Change address or delete…
        </Button>
      </div>
      <SettingsSheet drop={drop} me={me} instance={instance} open={sheet} onOpenChange={setSheet} onDeleted={onDeleted} onRenamed={onRenamed} />
    </div>
  )
}
