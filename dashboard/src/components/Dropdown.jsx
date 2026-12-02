import { useCallback, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { nextDropdownIndex } from '../dropdown.js'
import { CheckIcon, ChevronDownIcon } from '../icons.jsx'

const TRIGGER_STYLE =
  'inline-flex w-full items-center justify-between gap-2 rounded-lg border border-stone-300 bg-white px-3 py-2 text-left text-sm text-stone-800 transition-colors hover:bg-stone-50 focus:border-amber-600 focus:outline-none focus:ring-1 focus:ring-amber-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-100 dark:hover:bg-stone-800'

const MENU_STYLE =
  'fixed z-[80] max-h-80 w-max max-w-[calc(100vw-1rem)] overflow-y-auto rounded-xl border border-stone-200 bg-white p-1.5 shadow-xl dark:border-stone-700 dark:bg-stone-900'

const OPTION_STYLE =
  'flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm transition-colors focus:outline-none focus:ring-1 focus:ring-inset focus:ring-amber-600 disabled:cursor-not-allowed disabled:opacity-50'

function sameValue(left, right) {
  return String(left ?? '') === String(right ?? '')
}

function optionGroups(options) {
  return options.reduce((groups, option) => {
    const label = option.group || null
    const current = groups.at(-1)
    if (current?.label === label) current.options.push(option)
    else groups.push({ label, options: [option] })
    return groups
  }, [])
}

function focusOutsideMenu(trigger, menu, backwards) {
  const candidates = [...document.querySelectorAll(
    'a[href], button:not([disabled]), input:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
  )].filter((element) => (
    !menu?.contains(element) &&
    element.getAttribute('aria-hidden') !== 'true' &&
    element.getClientRects().length > 0
  ))
  const current = candidates.indexOf(trigger)
  const next = candidates[current + (backwards ? -1 : 1)]
  if (next) next.focus()
  else trigger?.focus()
}

export default function Dropdown({
  id,
  value,
  options = [],
  onChange,
  ariaLabel,
  title,
  disabled = false,
  className = '',
  triggerClassName = '',
  menuClassName = '',
  align = 'left',
  placeholder = 'Select an option',
  renderValue,
  renderOption,
  name,
}) {
  const generatedID = useId().replaceAll(':', '')
  const controlID = id || `dropdown-${generatedID}`
  const menuID = `${controlID}-menu`
  const rootRef = useRef(null)
  const triggerRef = useRef(null)
  const menuRef = useRef(null)
  const initialFocusRef = useRef('selected')
  const [open, setOpen] = useState(false)
  const [position, setPosition] = useState(null)
  const selected = options.find((option) => sameValue(option.value, value)) || null

  const close = useCallback((restoreFocus = false) => {
    setOpen(false)
    if (restoreFocus) requestAnimationFrame(() => triggerRef.current?.focus())
  }, [])

  const openMenu = (initialFocus = 'selected') => {
    if (disabled || options.length === 0) return
    initialFocusRef.current = initialFocus
    setPosition(null)
    setOpen(true)
  }

  const updatePosition = useCallback(() => {
    const trigger = triggerRef.current
    const menu = menuRef.current
    if (!trigger || !menu) return

    const margin = 8
    const gap = 6
    const triggerRect = trigger.getBoundingClientRect()
    const maximumWidth = Math.max(0, window.innerWidth - margin * 2)
    const width = Math.min(Math.max(triggerRect.width, menu.scrollWidth), maximumWidth)
    const height = menu.getBoundingClientRect().height
    let left = align === 'right' ? triggerRect.right - width : triggerRect.left
    left = Math.min(Math.max(margin, left), Math.max(margin, window.innerWidth - width - margin))

    let top = triggerRect.bottom + gap
    if (top + height > window.innerHeight - margin && triggerRect.top - height - gap >= margin) {
      top = triggerRect.top - height - gap
    }
    top = Math.min(Math.max(margin, top), Math.max(margin, window.innerHeight - height - margin))
    setPosition({
      top,
      left,
      minWidth: triggerRect.width,
      maxWidth: maximumWidth,
      maxHeight: Math.max(0, window.innerHeight - margin * 2),
    })
  }, [align])

  useLayoutEffect(() => {
    if (!open) return undefined

    updatePosition()
    const focusFrame = requestAnimationFrame(() => {
      const menu = menuRef.current
      const items = [...(menu?.querySelectorAll('button[data-dropdown-option]:not(:disabled)') || [])]
      if (items.length === 0) return
      const selectedItem = menu.querySelector('button[data-selected="true"]:not(:disabled)')
      if (initialFocusRef.current === 'first') items[0].focus()
      else if (initialFocusRef.current === 'last') items.at(-1).focus()
      else (selectedItem || items[0]).focus()
    })

    const handleOutside = (event) => {
      if (!rootRef.current?.contains(event.target) && !menuRef.current?.contains(event.target)) close()
    }
    const handleEscape = (event) => {
      if (event.key === 'Escape') close(true)
    }
    window.addEventListener('resize', updatePosition)
    window.addEventListener('scroll', updatePosition, true)
    document.addEventListener('pointerdown', handleOutside)
    document.addEventListener('keydown', handleEscape)
    return () => {
      cancelAnimationFrame(focusFrame)
      window.removeEventListener('resize', updatePosition)
      window.removeEventListener('scroll', updatePosition, true)
      document.removeEventListener('pointerdown', handleOutside)
      document.removeEventListener('keydown', handleEscape)
    }
  }, [close, open, updatePosition])

  const choose = (option) => {
    if (option.disabled) return
    onChange?.(option.value, option)
    close(true)
  }

  const handleTriggerKeyDown = (event) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      openMenu(event.key === 'ArrowDown' ? 'first' : 'last')
    }
  }

  const handleMenuKeyDown = (event) => {
    const menu = menuRef.current
    const items = [...(menu?.querySelectorAll('button[data-dropdown-option]:not(:disabled)') || [])]
    if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      event.preventDefault()
      const current = items.indexOf(document.activeElement)
      items[nextDropdownIndex(items.length, current, event.key)]?.focus()
      return
    }
    if (event.key === 'Tab') {
      event.preventDefault()
      setOpen(false)
      requestAnimationFrame(() => focusOutsideMenu(triggerRef.current, menu, event.shiftKey))
    }
  }

  const menu = open && typeof document !== 'undefined' ? createPortal(
    <div
      ref={menuRef}
      id={menuID}
      role="menu"
      aria-label={ariaLabel || title || undefined}
      aria-labelledby={!ariaLabel && !title ? controlID : undefined}
      onKeyDown={handleMenuKeyDown}
      className={`${MENU_STYLE} ${menuClassName}`}
      style={{
        top: position?.top ?? 0,
        left: position?.left ?? 0,
        minWidth: position?.minWidth,
        maxWidth: position?.maxWidth,
        maxHeight: position?.maxHeight ?? 'calc(100vh - 1rem)',
        visibility: position ? 'visible' : 'hidden',
      }}
    >
      {optionGroups(options).map((group, groupIndex) => (
        <div
          key={`${group.label || 'options'}-${groupIndex}`}
          role={group.label ? 'group' : 'presentation'}
          aria-label={group.label || undefined}
        >
          {group.label && (
            <div role="presentation" className="px-3 pb-1 pt-2 text-[10px] font-semibold uppercase tracking-wide text-stone-400 dark:text-stone-500">
              {group.label}
            </div>
          )}
          {group.options.map((option) => {
            const checked = sameValue(option.value, value)
            return (
              <button
                key={String(option.value)}
                type="button"
                role="menuitemradio"
                aria-checked={checked}
                data-dropdown-option
                data-selected={checked ? 'true' : 'false'}
                disabled={option.disabled}
                lang={option.lang}
                onClick={() => choose(option)}
                className={`${OPTION_STYLE} ${
                  checked
                    ? 'bg-amber-100 text-amber-900 dark:bg-amber-950/70 dark:text-amber-200'
                    : 'text-stone-700 hover:bg-stone-100 dark:text-stone-200 dark:hover:bg-stone-800'
                } ${option.className || ''}`}
              >
                {renderOption ? renderOption(option, { selected: checked }) : (
                  <>
                    {option.prefix}
                    <span className="min-w-0 flex-1 truncate">{option.label}</span>
                  </>
                )}
                {checked && <CheckIcon className="ml-auto h-4 w-4 shrink-0" />}
              </button>
            )
          })}
        </div>
      ))}
    </div>,
    document.body
  ) : null

  return (
    <span ref={rootRef} className={`relative block min-w-0 ${className}`}>
      {name && <input type="hidden" name={name} value={value ?? ''} />}
      <button
        ref={triggerRef}
        id={controlID}
        type="button"
        disabled={disabled || options.length === 0}
        title={title}
        aria-label={ariaLabel}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuID : undefined}
        onClick={() => (open ? close(true) : openMenu())}
        onKeyDown={handleTriggerKeyDown}
        className={`${TRIGGER_STYLE} ${triggerClassName}`}
      >
        <span className="min-w-0 flex-1 truncate">
          {renderValue ? renderValue(selected) : selected?.label ?? placeholder}
        </span>
        <ChevronDownIcon className={`h-4 w-4 shrink-0 text-stone-400 transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>
      {menu}
    </span>
  )
}
