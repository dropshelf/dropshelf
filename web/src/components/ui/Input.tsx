import type { InputHTMLAttributes, Ref, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { cn } from './cn'

/**
 * control is the one border treatment every field shares: the visible --input border, darker on
 * hover, its own border turned --ring while focused (no outline or ring outside it, so a field never
 * shows a second border), the danger border when invalid, and the same height in every state so a
 * state change never shifts the layout around it.
 */
export const control =
  'rounded-sm border border-input bg-card text-foreground placeholder:text-muted-foreground hover:border-input-hover outline-none focus:border-ring aria-invalid:border-danger disabled:cursor-not-allowed disabled:bg-muted disabled:text-muted-foreground disabled:hover:border-input'

type Invalid = { invalid?: boolean }

export function Input({ invalid, className = '', ...rest }: InputHTMLAttributes<HTMLInputElement> & Invalid & { ref?: Ref<HTMLInputElement> }) {
  return <input {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'h-9 px-3 text-sm', className)} />
}

export function Textarea({ invalid, className = '', ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement> & Invalid & { ref?: Ref<HTMLTextAreaElement> }) {
  return <textarea {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'px-3 py-2 text-sm', className)} />
}

export function Select({ invalid, className = '', ...rest }: SelectHTMLAttributes<HTMLSelectElement> & Invalid) {
  return <select {...rest} aria-invalid={invalid || rest['aria-invalid']} className={cn(control, 'h-9 pr-8 pl-3 text-sm', className)} />
}
