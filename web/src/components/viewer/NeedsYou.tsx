import { Hourglass, PenLine } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import { usePublishWithDialog } from '../drop/usePublishWithDialog'
import type { Drop, Instance, Version } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { timeBadge } from '../../lib/expiry'
import { dateFormat } from '../../lib/retention'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import { waitingVersion } from '../../lib/versions'

/**
 * NeedsYou sits above the tabs on the reader's own drops when something needs them: a version
 * a draft waiting to be published, with Preview and Publish v5, or fewer than 7 days left, with Other lengths
 * and Extend 1 month. The actions sit on the right, words only, the filled one last. Gone once handled.
 */
export default function NeedsYou({ drop, owner, instance, versions, onPreview, onOtherLengths }: { drop: Drop; owner: boolean; instance: Instance; versions: Version[]; onPreview: (v: Version) => void; onOtherLengths: () => void }) {
  const publish = usePublishWithDialog(drop.slug, () => window.open(drop.url, '_blank', 'noopener'))
  const extend = useUpdateRetention(drop.slug)
  const toast = useToast()
  const waiting = waitingVersion(drop, versions)
  // The time card is the owner's; the draft card is whoever uploaded the draft's.
  const time = owner ? timeBadge(drop) : null
  if (!waiting && !time) return null
  const refused = (e: Error) => toast.show(detailOf(e), [], { role: 'alert' })
  const month = instance.retention.presets.includes('30d') ? '30d' : instance.retention.default
  return (
    // A draft is work in progress, not a risk: its card is neutral. Time running out is a warning.
    <section aria-label="Needs you" className={cn('mx-4 mt-4 space-y-2 rounded-card border p-3 text-sm', waiting ? 'border-border bg-muted' : 'border-warning-line bg-warning-soft')}>
      {waiting ? (
        <>
          <p className="flex items-center gap-1.5 font-semibold text-foreground">
            <PenLine aria-hidden="true" className="size-4 text-muted-foreground" />Draft v{waiting.version}
          </p>
          <p className="text-muted-foreground">Uploaded, not published yet.</p>
          <div className="flex justify-end gap-1.5">
            {waiting.previewUrl && (
              <a href={waiting.previewUrl} onClick={(e) => { e.preventDefault(); onPreview(waiting) }} className="inline-flex h-7 items-center gap-1.5 rounded-md border border-input bg-card px-2.5 text-label font-medium hover:bg-subtle focus-ring [&_svg]:size-3.5">
                Preview
              </a>
            )}
            <Button size="sm" loading={publish.isPending} onClick={() => publish.publish(waiting.id, { onSuccess: () => toast.show(`v${waiting.version} of ${drop.slug} is published`), onError: refused })}>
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
            <p className="text-muted-foreground">This drop goes offline {drop.expiresAt ? dateFormat.format(new Date(drop.expiresAt)) : ''} unless you extend it.</p>
            <div className="flex justify-end gap-1.5">
              <Button variant="outline" size="sm" onClick={onOtherLengths}>
                Other lengths
              </Button>
              <Button size="sm" loading={extend.isPending} onClick={() => extend.mutate(month, { onSuccess: () => toast.show(`${drop.slug} extended`), onError: refused })}>
                Extend 1 month
              </Button>
            </div>
          </>
        )
      )}
      {publish.dialog}
    </section>
  )
}
