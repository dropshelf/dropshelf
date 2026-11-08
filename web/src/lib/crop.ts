/**
 * The profile photo's crop (design/components/profile.md, Photo): a circle over the chosen image,
 * kept in the image's own pixels so the picture on screen can be any size. x and y are the circle's
 * top left corner, d its diameter; the circle always lies wholly inside the image.
 */
export type Crop = { x: number; y: number; d: number }

/** The smallest circle offered: a tenth of the image's short side, at least 48px, never more than the side itself. */
export function minDiameter(w: number, h: number): number {
  const side = Math.min(w, h)
  return Math.min(side, Math.max(48, side * 0.1))
}

/** The circle a new image starts with: as large as it can be, centred. */
export function initialCrop(w: number, h: number): Crop {
  const d = Math.min(w, h)
  return { x: (w - d) / 2, y: (h - d) / 2, d }
}

/** clampCrop keeps a circle inside the image and within its sizes, moving it rather than shrinking it. */
export function clampCrop(c: Crop, w: number, h: number): Crop {
  const d = Math.min(Math.max(c.d, minDiameter(w, h)), Math.min(w, h))
  return { d, x: Math.min(Math.max(c.x, 0), w - d), y: Math.min(Math.max(c.y, 0), h - d) }
}

/** moveCrop moves the circle by dx, dy image pixels. */
export function moveCrop(c: Crop, dx: number, dy: number, w: number, h: number): Crop {
  return clampCrop({ ...c, x: c.x + dx, y: c.y + dy }, w, h)
}

/** resizeCrop gives the circle a new diameter around the same centre, then keeps it inside the image. */
export function resizeCrop(c: Crop, d: number, w: number, h: number): Crop {
  const cx = c.x + c.d / 2
  const cy = c.y + c.d / 2
  const size = Math.min(Math.max(d, minDiameter(w, h)), Math.min(w, h))
  return clampCrop({ x: cx - size / 2, y: cy - size / 2, d: size }, w, h)
}

/** The saved photo is a square of the circle's pixels, at most this many on a side. */
export const OUTPUT_MAX = 512

/**
 * cropToFile draws the circle's square onto a canvas and returns it as a file to upload. A JPEG stays
 * JPEG; anything else becomes PNG, which every browser can write (not all can write WebP). If that
 * comes out over the server's limit, it is written again as JPEG, which is far smaller.
 */
export async function cropToFile(img: HTMLImageElement, c: Crop, type: string, maxBytes: number): Promise<File> {
  const side = Math.max(1, Math.round(Math.min(OUTPUT_MAX, c.d)))
  const canvas = document.createElement('canvas')
  canvas.width = side
  canvas.height = side
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('This browser cannot crop images.')
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(img, c.x, c.y, c.d, c.d, 0, 0, side, side)
  const as = (t: string) =>
    new Promise<Blob>((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('The photo could not be prepared.'))), t, 0.9))
  let out = type === 'image/jpeg' ? 'image/jpeg' : 'image/png'
  let blob = await as(out)
  if (blob.size > maxBytes && out !== 'image/jpeg') {
    out = 'image/jpeg'
    blob = await as(out)
  }
  return new File([blob], out === 'image/jpeg' ? 'photo.jpg' : 'photo.png', { type: out })
}
