import { Building2, Lock, Users, type LucideIcon } from 'lucide-react'
import type { Visibility } from '../../api/types'

/**
 * visibilityWord is who can open a drop, in the three words the design uses everywhere
 * (design-system.html, Rules: Visibility): Organization, Restricted, Private. The API's `public` is
 * shown as Organization.
 */
export const visibilityWord: Record<Visibility, string> = { public: 'Organization', restricted: 'Restricted', private: 'Private' }

/** visibilityIcon is each word's icon: a building, two people, a lock. */
export const visibilityIcon: Record<Visibility, LucideIcon> = { public: Building2, restricted: Users, private: Lock }
