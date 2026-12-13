import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import { api } from './api.js'
import { useAuth } from './auth.jsx'

export const DEFAULT_FEATURES = Object.freeze({
  dashboard: true,
  dashboard_topology: true,
  dashboard_terraform_import: true,
  dashboard_sidebar: true,
  dashboard_service_icons: true,
  dashboard_service_catalog: true,
  dashboard_resource_selection: true,
  dashboard_overview_layout: true,
  dashboard_marketplace: true,
})

const FeaturesContext = createContext(DEFAULT_FEATURES)

export function mergeFeatures(payload) {
  const remote = payload?.features
  if (!remote || typeof remote !== 'object') return DEFAULT_FEATURES
  const next = { ...DEFAULT_FEATURES }
  for (const key of Object.keys(DEFAULT_FEATURES)) {
    if (typeof remote[key] === 'boolean') {
      next[key] = remote[key]
    }
  }
  return next
}

export function FeaturesProvider({ children, pollIntervalMs = 30000 }) {
  const { loading: authLoading, enabled: authEnabled, principal } = useAuth()
  const [features, setFeatures] = useState(DEFAULT_FEATURES)
  const canPoll = !authLoading && (!authEnabled || Boolean(principal))

  const refresh = useCallback(async () => {
    if (!canPoll) return
    try {
      const data = await api('/api/v1/features')
      setFeatures(mergeFeatures(data))
    } catch {
      // Retain last-known-good feature flags on transient errors.
    }
  }, [canPoll])

  useEffect(() => {
    if (!canPoll) {
      setFeatures(DEFAULT_FEATURES)
      return undefined
    }
    refresh()
    if (!pollIntervalMs || pollIntervalMs <= 0) return undefined
    const timer = window.setInterval(refresh, pollIntervalMs)
    const onFocus = () => refresh()
    window.addEventListener('focus', onFocus)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener('focus', onFocus)
    }
  }, [canPoll, refresh, pollIntervalMs])

  return (
    <FeaturesContext.Provider value={features}>
      {children}
    </FeaturesContext.Provider>
  )
}

export function useFeatures() {
  return useContext(FeaturesContext)
}

export function useFeature(key) {
  const features = useContext(FeaturesContext)
  return features[key] !== false
}

export function FeatureDisabled({ name }) {
  return (
    <div className="mx-auto max-w-xl px-6 py-16 text-center">
      <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">
        {name} is disabled
      </h2>
      <p className="mt-2 text-sm text-stone-500 dark:text-stone-400">
        This dashboard feature is currently turned off by your feature-delivery configuration (Flagsmith).
      </p>
    </div>
  )
}
