import type { Drop, Instance, User } from '../../api/types'
import { canAdminister, visibilityNote } from '../../lib/roles'
import Availability from './Availability'
import SharingPanel from '../drop/SharingPanel'
import { section, sectionHead, sectionTitle } from './box'
import DetailsForm from '../drop/DetailsForm'
import DataSection from './DataSection'
import DeleteSection from './DeleteSection'

/**
 * Settings is the panel's third tab, on drops the reader can edit (design-system.html, Drop
 * settings): sections divided by hairlines, each heading carrying its current value at its right so
 * the controls need no helper line. Details (name, address and description) share one Save since
 * they are typed; Stays online and Who can view act at once (the API has one call per setting), so
 * there is no Save bar for the panel. Then Data, and Delete this drop last.
 */
export default function Settings({
  drop,
  me,
  instance,
  onDeleted,
  onRenamed,
  askDelete = false,
}: {
  drop: Drop
  me: User
  instance: Instance
  onDeleted: () => void
  onRenamed: (slug: string) => void
  /** askDelete says the reader arrived from Delete… (#delete), which opens the confirmation. */
  askDelete?: boolean
}) {
  const administer = canAdminister(drop, me)
  return (
    <div className="grid px-4 pt-2 pb-4">
      <section data-section="name" aria-labelledby="name-heading" className={section}>
        <div className={sectionHead}>
          <h3 id="name-heading" className={sectionTitle}>
            Details
          </h3>
        </div>
        {/* Name, address and description under one Save; key: another drop starts it afresh. */}
        <DetailsForm key={drop.slug} drop={drop} instance={instance} onRenamed={onRenamed} />
      </section>
      <section data-section="keep" tabIndex={-1} aria-labelledby="keep-heading" className={section}>
        {/* key: another drop's retention starts the control afresh, a half-picked date included. */}
        <Availability key={drop.slug} drop={drop} rules={instance.retention} owner={administer} headingId="keep-heading" />
      </section>
      <section data-section="access" tabIndex={-1} aria-labelledby="see-heading" className={section}>
        <div className={sectionHead}>
          <h3 id="see-heading" className={sectionTitle}>
            Who can view
          </h3>
        </div>
        {administer ? <SharingPanel drop={drop} me={me} /> : <p className="text-xs text-text-muted">{visibilityNote[drop.visibility]} Only the owner or an admin changes who can view it.</p>}
      </section>
      <DataSection drop={drop} instance={instance} className={section} />
      {administer && (
        <div data-section="delete" className={section}>
          <DeleteSection key={drop.slug} drop={drop} onDeleted={onDeleted} asked={askDelete} />
        </div>
      )}
    </div>
  )
}
