import { useEffect, useRef } from 'react'

export function useModalDialog(open: boolean, onClose: () => void) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  const onCloseRef = useRef(onClose)
  onCloseRef.current = onClose

  useEffect(() => {
    const dialog = dialogRef.current
    if (!open || !dialog) return

    const handleCancel = (event: Event) => {
      event.preventDefault()
      onCloseRef.current()
    }
    dialog.addEventListener('cancel', handleCancel)
    if (!dialog.open) dialog.showModal()
    const focusFrame = window.requestAnimationFrame(() => {
      dialog.querySelector<HTMLElement>('[autofocus], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled])')?.focus()
    })

    return () => {
      window.cancelAnimationFrame(focusFrame)
      dialog.removeEventListener('cancel', handleCancel)
      if (dialog.open) dialog.close()
      triggerRef.current?.focus()
    }
  }, [open])

  return {
    dialogRef,
    triggerRef,
    rememberTrigger: (element: HTMLButtonElement) => { triggerRef.current = element },
  }
}
