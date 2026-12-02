import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'

const THEME_KEY = 'nimbus-theme'

function readStoredTheme() {
  try {
    const t = localStorage.getItem(THEME_KEY)
    if (t === 'dark' || t === 'light') return t
  } catch {
    /* storage unavailable */
  }
  if (typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches) {
    return 'dark'
  }
  return 'light'
}

function applyTheme(theme) {
  document.documentElement.classList.toggle('dark', theme === 'dark')
}

// Theme is persisted locally (instant, offline-safe) and mirrored into the
// server-side settings store so the preference survives across devices.
export function useTheme() {
  const [theme, setTheme] = useState(() => {
    const t = readStoredTheme()
    applyTheme(t)
    return t
  })

  const toggle = useCallback(() => {
    setTheme((prev) => {
      const next = prev === 'dark' ? 'light' : 'dark'
      applyTheme(next)
      try {
        localStorage.setItem(THEME_KEY, next)
      } catch {
        /* storage unavailable */
      }
      api('/api/v1/settings', { method: 'PUT', body: { theme: next } }).catch(() => {})
      return next
    })
  }, [])

  return { theme, toggle }
}

// Poll `fn` every `intervalMs`; also runs once immediately.
export function usePolling(fn, intervalMs, deps = []) {
  const fnRef = useRef(fn)
  fnRef.current = fn
  useEffect(() => {
    let cancelled = false
    const run = () => {
      if (!cancelled) fnRef.current()
    }
    run()
    if (!intervalMs) return undefined
    const id = setInterval(run, intervalMs)
    return () => {
      cancelled = true
      clearInterval(id)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [intervalMs, ...deps])
}

// Animate a numeric value from 0 to `target` with ease-out. Used for the
// monthly cost counter card.
export function useCountUp(target, durationMs = 900) {
  const [value, setValue] = useState(0)
  useEffect(() => {
    const to = Number(target) || 0
    if (to === 0) {
      setValue(0)
      return undefined
    }
    let raf
    const start = performance.now()
    const tick = (now) => {
      const p = Math.min(1, (now - start) / durationMs)
      const eased = 1 - Math.pow(1 - p, 3)
      setValue(to * eased)
      if (p < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, durationMs])
  return value
}

export function useLocalStorage(key, initial) {
  const [value, setValue] = useState(() => {
    try {
      const v = localStorage.getItem(key)
      return v !== null ? JSON.parse(v) : initial
    } catch {
      return initial
    }
  })
  const set = useCallback(
    (v) => {
      setValue(v)
      try {
        localStorage.setItem(key, JSON.stringify(v))
      } catch {
        /* storage unavailable */
      }
    },
    [key]
  )
  return [value, set]
}
