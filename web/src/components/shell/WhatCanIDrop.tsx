import { FolderUp } from 'lucide-react'
import type { Instance } from '../../api/types'
import { limitLines } from '../../lib/usage'
import Dialog from '../ui/Dialog'

/**
 * WhatCanIDrop repeats the rules for uploads, in the usage card's words plus the one sentence about
 * index.html: help lives where it is needed, at the drop zone and in upload errors, and this menu
 * entry is where to find it again.
 */
export default function WhatCanIDrop({ open, onOpenChange, instance }: { open: boolean; onOpenChange: (o: boolean) => void; instance: Instance }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange} icon={<FolderUp />} title="What can I drop?" description="A folder of built files, or a zip of one. It goes online at its own address for as long as you keep it.">
      <ul className="space-y-2 text-sm">
        <li>
          <b className="font-medium">index.html at the top.</b> <span className="text-text-muted">Usually the folder your tool builds: dist, build or out.</span>
        </li>
        {limitLines(instance).map((line) => {
          const [strong, rest] = line.split(' · ')
          return (
            <li key={line}>
              <b className="font-medium">{strong}</b>
              {rest && <span className="text-text-muted"> · {rest}</span>}
            </li>
          )
        })}
      </ul>
    </Dialog>
  )
}
