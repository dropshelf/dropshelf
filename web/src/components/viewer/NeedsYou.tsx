import { CalendarPlus, Eye, Hourglass, PenLine, Radio } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import { usePublishWithDialog } from '../drop/usePublishWithDialog'
import type { Drop, Instance, Version } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { timeBadge } from '../../lib/expiry'
import { dateFormat } from '../../lib/retention'
import Button from '../ui/Button'
import { waitingVersion } from '../../lib/versions'

/**
 * NeedsYou sits above the tabs on the reader's own drops when something needs them: a version
 * a draft waiting to be published, with Preview and Publish v5, or fewer than 7 days left, with Extend 1 month
 * and Other lengths. Gone once handled.
 */
export default function NeedsYou({ drop, instance, versions, onPreview, onOtherLengths }: { drop: Drop; instance: Instance; versions: Version[]; onPreview: (v: Version) => void; onOtherLengths: () => void }) {
  const publish = usePublishWithDialog(drop.slug, () => window.open(drop.url, '_blank', 'noopener'))
  const extend = useUpdateRetention(drop.slug)
  const toast = useToast()
  const waiting = waitingVersion(drop, versions)
  const time = timeBadge(drop)
  if (!waiting && !time) return null
  const refused = (e: Error) => toast.show(detailOf(e), [], { role: 'alert' })
  const month = instance.retention.presets.includes('30d') ? '30d' : instance.retention.default
  return (
    <section aria-label="Needs you" className="mx-4 mt-4 space-y-2 rounded-card border border-warning-line bg-warning-soft p-3 text-sm">
      {waiting ? (
        <>
          <p className="flex items-center gap-1.5 font-semibold text-warning">
            <PenLine aria-hidden="true" className="size-4" />v{waiting.version} is a draft
          </p>
          <p className="text-muted-foreground">Uploaded, not published yet.</p>
          <div className="flex gap-1.5">
            {waiting.previewUrl && (
              <a href={waiting.previewUrl} onClick={(e) => { e.preventDefault(); onPreview(waiting) }} className="inline-flex h-7 items-center gap-1.5 rounded-md border border-input bg-card px-2.5 text-label font-medium hover:bg-subtle focus-ring [&_svg]:size-3.5">
                <Eye aria-hidden="true" />
                Preview
              </a>
            )}
            <Button size="sm" loading={publish.isPending} onClick={() => publish.publish(waiting.id, { onSuccess: () => toast.show(`v${waiting.version} of ${drop.slug} is published`), onError: refused })}>
              <Radio aria-hidden="true" />
              Publish v{waiting.version}
            </Button>
          </div>
        </>
      ) : (
        time && (
          <>
            <p className="flex items-center gap-1.5 font-semibold text-warning">
              <Hourglass aria-hidden="true" className="size-4" />
              {time.text}
            </p>
            <p className="text-muted-foreground">It goes offline {drop.expiresAt ? dateFormat.format(new Date(drop.expiresAt)) : ''} unless you extend it.</p>
            <div className="flex gap-1.5">
              <Button size="sm" loading={extend.isPending} onClick={() => extend.mutate(month, { onSuccess: () => toast.show(`${drop.slug} extended`), onError: refused })}>
                <CalendarPlus aria-hidden="true" />
                Extend 1 month
              </Button>
              <Button variant="outline" size="sm" onClick={onOtherLengths}>
                Other lengths
              </Button>
            </div>
          </>
        )
      )}
      {publish.dialog}
    </section>
  )
}
