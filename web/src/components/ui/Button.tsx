import type { ButtonHTMLAttributes } from 'react'

// disabled: styling is the second signal a disabled control needs, next to the attribute itself.
const variants = {
  primary: 'bg-brand text-white hover:bg-blue-700 disabled:bg-gray-300',
  secondary: 'border border-gray-300 bg-white text-ink hover:bg-gray-50 disabled:text-gray-400',
  danger: 'bg-red text-white hover:bg-red-700 disabled:bg-gray-300',
}

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: keyof typeof variants }

/**
 * Button is the one place the dashboard's button styling lives. type defaults to button and is
 * spread over afterwards, so a caller inside a form asks for type="submit" explicitly rather than
 * getting a submit by accident from HTML's own default.
 */
export default function Button({ variant = 'primary', className = '', ...rest }: ButtonProps) {
  return (
    <button
      type="button"
      {...rest}
      className={`rounded-md px-3 py-1.5 text-sm font-medium focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand ${variants[variant]} ${className}`}
    />
  )
}
