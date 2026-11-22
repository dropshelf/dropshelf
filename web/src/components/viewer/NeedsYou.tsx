import { Hourglass, PenLine } from 'lucide-react'
import { detailOf } from '../../api/client'
import { useUpdateRetention } from '../../api/queries'
import { usePublishWithDialog } from '../drop/usePublishWithDialog'
import type { Drop, Instance, Version } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { timeBadge, updatedAgo } from '../../lib/expiry'
import { dateFormat } from '../../lib/retention'
import Button from '../ui/Button'
import { buttonClass } from '../ui/buttonClass'
import { cn } from '../ui/cn'
import { waitingVersion } from '../../lib/versions'

/**
 * NeedsYou is the callout above the name on the reader's own drops when something needs them
 * (design-system.html, Callouts, .needs): a draft waiting to be published, grey, with Preview and
 * Publish v5, or fewer than 7 days left, amber, with Other lengths and Extend 1 month. A soft fill
 * with no border; the actions sit at the bottom right, the filled one last. Gone once handled.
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
  const ago = waiting ? updatedAgo(new Date(waiting.createdAt)) : ''
  return (
    // A draft is work in progress, not a risk: its callout is grey. Time running out is amber.
    <section aria-label="Needs you" className={cn('mx-3.5 mt-3.5 grid shrink-0 gap-1 rounded-card p-3 text-label', waiting ? 'bg-sunken shadow-[inset_0_0_0_1px_var(--line)]' : 'bg-warning-soft')}>
      {waiting ? (
        <>
          <p className="flex items-center gap-[7px] font-semibold text-text">
            <PenLine aria-hidden="true" className="size-[15px]" />
            Draft v{waiting.version}
          </p>
          <p className="mb-1.5 text-text-muted">Uploaded{ago ? ` ${ago}` : ''}, not published yet.</p>
          <div className="flex justify-end gap-1.5">
            {waiting.previewUrl && (
              <a href={waiting.previewUrl} onClick={(e) => { e.preventDefault(); onPreview(waiting) }} className={buttonClass({ variant: 'secondary', size: 'sm' })}>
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
            <p className="flex items-center gap-[7px] font-semibold text-warning">
              <Hourglass aria-hidden="true" className="size-[15px]" />
              {time.text}
            </p>
            <p className="mb-1.5 text-text-muted">This drop goes offline {drop.expiresAt ? dateFormat.format(new Date(drop.expiresAt)) : ''} unless you extend it.</p>
            <div className="flex justify-end gap-1.5">
              <Button variant="secondary" size="sm" onClick={onOtherLengths}>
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
