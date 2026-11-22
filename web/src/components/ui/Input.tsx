import type { InputHTMLAttributes, Ref, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { cn } from './cn'

/**
 * control is the one border treatment every field shares (design-system.html, Fields): the
 * --line-field border, --text-muted on hover, the focus border with a soft 3px ring while focused,
 * the danger border when invalid, and the same height in every state.
 */
export const control =
  'rounded-md border border-line-field bg-surface text-text placeholder:text-faint hover:border-text-muted outline-none transition-[border-color,box-shadow] duration-[120ms] focus:border-focus focus:shadow-[0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)] aria-invalid:border-danger disabled:cursor-not-allowed disabled:bg-sunken disabled:text-faint disabled:hover:border-line-field'

type Invalid = { invalid?: boolean }

export function Input({ invalid, className = '', ...rest }: InputHTMLAttributes<HTMLInputElement> & Invalid & { ref?: Ref<HTMLInputElement> }) {
  return <input {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'h-8 px-2.5 text-label', className)} />
}

export function Textarea({ invalid, className = '', ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement> & Invalid & { ref?: Ref<HTMLTextAreaElement> }) {
  return <textarea {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'px-2.5 py-2 text-label', className)} />
}

export function Select({ invalid, className = '', ...rest }: SelectHTMLAttributes<HTMLSelectElement> & Invalid) {
  return <select {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'h-8 pr-8 pl-2.5 text-label', className)} />
}
