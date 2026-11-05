import { useState } from 'react'
import { detailOf } from '../../api/client'
import { useDeleteDrop } from '../../api/queries'
import type { Drop, Instance, User } from '../../api/types'
import { hostOf } from '../../lib/drops'
import { canAdminister } from '../../lib/roles'
import DataCard from '../drop/DataCard'
import FilesCard from '../drop/FilesCard'
import RenameForm from '../drop/RenameForm'
import Button from '../ui/Button'
import Sheet from '../ui/Sheet'

/**
 * SettingsSheet is the full settings, from the viewer's footer: the address (rename), the Data and
 * Files cards when the instance enables them, and Delete, which asks first inline rather than in a
 * third overlay. Deleting closes the viewer; renaming follows the new address.
 */
export default function SettingsSheet({ drop, me, instance, open, onOpenChange, onDeleted, onRenamed }: { drop: Drop; me: User; instance: Instance; open: boolean; onOpenChange: (o: boolean) => void; onDeleted: () => void; onRenamed: (slug: string) => void }) {
  const del = useDeleteDrop(drop.slug, {
    onDeleted: () => {
      onOpenChange(false)
      onDeleted()
    },
  })
  const [confirm, setConfirm] = useState(false)
  const administer = canAdminister(drop, me)
  const host = hostOf(drop)
  return (
    <Sheet open={open} onOpenChange={(o) => { onOpenChange(o); if (!o) { setConfirm(false); del.reset() } }} title={`Settings for ${drop.slug}`} description="The address, the data and files behind the drop, and deleting it.">
      <div className="space-y-8 px-6 py-4">
        <section aria-labelledby="rename-heading" className="space-y-2">
          <h3 id="rename-heading" className="text-sm font-semibold">
            Address
          </h3>
          <RenameForm drop={drop} instance={instance} onRenamed={onRenamed} />
        </section>
        {instance.platform.db.enabled && instance.platform.db.limits && <DataCard drop={drop} limits={instance.platform.db.limits} />}
        {instance.platform.files.enabled && <FilesCard drop={drop} />}
        {administer && (
          <section aria-labelledby="delete-heading" className="space-y-2">
            <h3 id="delete-heading" className="text-sm font-semibold">
              Delete
            </h3>
            {confirm ? (
              <div className="space-y-3 rounded-md border border-danger-line bg-danger-soft p-3 text-sm">
                <p>
                  <span className="font-mono">{host}</span> will stop working within a minute, and the name becomes available to anyone. This cannot be undone.
                </p>
                {del.isError && (
                  <p role="alert" className="text-danger">
                    {detailOf(del.error)}
                  </p>
                )}
                <div className="flex gap-2">
                  <Button variant="outline" size="sm" onClick={() => setConfirm(false)}>
                    Keep it
                  </Button>
                  <Button variant="danger" size="sm" loading={del.isPending} onClick={() => del.mutate()}>
                    Delete {drop.slug}
                  </Button>
                </div>
              </div>
            ) : (
              <Button variant="outline" size="sm" onClick={() => setConfirm(true)}>
                Delete…
              </Button>
            )}
          </section>
        )}
      </div>
    </Sheet>
  )
}
