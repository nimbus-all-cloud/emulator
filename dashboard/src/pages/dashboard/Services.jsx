import { useEffect, useMemo, useState } from 'react'
import { api, asArray, providerLabel } from '../../api.js'
import Dropdown from '../../components/Dropdown.jsx'
import ServiceIcon from '../../components/ServiceIcon.jsx'
import { SERVICE_CATALOG } from '../../serviceCatalog.js'
import { useDashboard } from './DashboardLayout.jsx'
import { RefreshIcon } from '../../icons.jsx'

const FALLBACK_REGIONS = {
  aws: ['us-east-1', 'us-east-2', 'us-west-1', 'us-west-2', 'eu-west-1', 'eu-central-1', 'ap-southeast-1', 'ap-northeast-1'],
  azure: ['eastus', 'eastus2', 'westus2', 'westeurope', 'northeurope', 'southeastasia'],
  gcp: ['us-central1', 'us-east1', 'us-west1', 'europe-west1', 'europe-west4', 'asia-east1'],
}

// Services that can run real containers when Docker is available (SPEC §8.2).
const DOCKER_BACKED = [
  { provider: 'aws', service: 'lambda', defaultImage: 'public.ecr.aws/lambda/{runtime}' },
  { provider: 'aws', service: 'rds', defaultImage: 'postgres:16-alpine / mysql:8' },
  { provider: 'azure', service: 'aks', defaultImage: 'rancher/k3s' },
  { provider: 'gcp', service: 'sql', defaultImage: 'postgres:16-alpine' },
  { provider: 'gcp', service: 'gke', defaultImage: 'rancher/k3s' },
]

function Toggle({ enabled, onChange, disabled }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={enabled}
      disabled={disabled}
      onClick={onChange}
      className={`relative h-6 w-11 shrink-0 rounded-full transition-colors disabled:opacity-50 ${
        enabled ? 'bg-emerald-500' : 'bg-stone-300 dark:bg-stone-700'
      }`}
    >
      <span
        className={`absolute left-0 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${
          enabled ? 'translate-x-[22px]' : 'translate-x-0.5'
        }`}
      />
    </button>
  )
}

export default function Services() {
  const { provider } = useDashboard()
  const [services, setServices] = useState([])
  const [fromApi, setFromApi] = useState(false)
  const [error, setError] = useState('')
  const [regions, setRegions] = useState(FALLBACK_REGIONS)
  const [defaultRegion, setDefaultRegion] = useState('us-east-1')
  const [images, setImages] = useState({})
  const [saved, setSaved] = useState('')

  const load = () => {
    api('/api/v1/services')
      .then((data) => {
        const list = asArray(data).map((s) => ({
          provider: s.provider,
          service: s.service || s.name,
          enabled: s.enabled !== false && s.enabled !== 0,
          count: s.resources ?? s.resource_count ?? s.count ?? 0,
        }))
        if (list.length > 0) {
          setServices(list)
          setFromApi(true)
        } else {
          setFromApi(false)
        }
        setError('')
      })
      .catch((e) => {
        setFromApi(false)
        setError(e.message)
      })
    api('/api/v1/regions')
      .then((data) => {
        const next = { ...FALLBACK_REGIONS }
        for (const p of ['aws', 'azure', 'gcp']) {
          if (Array.isArray(data?.[p]) && data[p].length > 0) next[p] = data[p]
        }
        setRegions(next)
      })
      .catch(() => {})
    api('/api/v1/settings')
      .then((s) => {
        if (s && typeof s === 'object') {
          if (s.default_region) setDefaultRegion(s.default_region)
          const imgs = {}
          for (const d of DOCKER_BACKED) {
            const v = s[`docker_image.${d.provider}.${d.service}`]
            if (v) imgs[`${d.provider}.${d.service}`] = v
          }
          setImages(imgs)
        }
      })
      .catch(() => {})
  }
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(load, [])

  const visible = useMemo(() => {
    const base =
      fromApi && services.length > 0
        ? services
        : Object.entries(SERVICE_CATALOG).flatMap(([p, names]) =>
            names.map((n) => ({ provider: p, service: n, enabled: true, count: 0 }))
          )
    return provider === 'all' ? base : base.filter((s) => s.provider === provider)
  }, [services, fromApi, provider])

  const toggle = async (s) => {
    const next = !s.enabled
    setServices((list) =>
      list.map((x) => (x.provider === s.provider && x.service === s.service ? { ...x, enabled: next } : x))
    )
    try {
      await api(`/api/v1/services/${s.provider}/${s.service}/toggle`, { method: 'POST' })
    } catch (e) {
      setError(e.message)
      load()
    }
  }

  const saveRegion = (region) => {
    setDefaultRegion(region)
    api('/api/v1/settings', { method: 'PUT', body: { default_region: region } }).catch((e) => setError(e.message))
  }

  const saveImage = (d, value) => {
    const key = `${d.provider}.${d.service}`
    setImages((m) => ({ ...m, [key]: value }))
    api('/api/v1/settings', { method: 'PUT', body: { [`docker_image.${key}`]: value } })
      .then(() => {
        setSaved(key)
        setTimeout(() => setSaved(''), 1500)
      })
      .catch((e) => setError(e.message))
  }

  return (
    <div className="space-y-6">
      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}
      {!fromApi && (
        <div className="rounded-lg border border-amber-300 bg-amber-50 px-4 py-2 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">
          Service registry endpoint is not responding — showing the static catalog. Toggles will apply once the
          gateway is reachable.
        </div>
      )}

      <div className="card flex flex-col gap-3 p-4 sm:flex-row sm:items-end">
        <div className="sm:w-72">
          <label className="label" htmlFor="default-region">Default region</label>
          <Dropdown
            id="default-region"
            value={defaultRegion}
            options={[...new Set([...regions.aws, ...regions.azure, ...regions.gcp])].map((region) => ({
              value: region,
              label: region,
            }))}
            onChange={saveRegion}
          />
        </div>
        <p className="text-sm text-stone-500 dark:text-stone-400">
          Applied to new resources that do not specify a region (NIMBUS_DEFAULT_REGION).
        </p>
        <button type="button" className="btn-secondary sm:ml-auto" onClick={load}>
          <RefreshIcon className="h-4 w-4" />
          Refresh
        </button>
      </div>

      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {visible.map((s) => (
          <div key={`${s.provider}/${s.service}`} className="card flex items-center justify-between gap-3 p-4">
            <div className="flex min-w-0 items-center gap-3">
              <ServiceIcon provider={s.provider} service={s.service} />
              <div className="min-w-0">
                <p className="truncate font-medium text-stone-900 dark:text-stone-100">{s.service}</p>
                <p className="text-xs text-stone-500 dark:text-stone-400">
                  {providerLabel(s.provider)}
                  {s.count ? ` · ${s.count} resource${s.count === 1 ? '' : 's'}` : ''}
                </p>
              </div>
            </div>
            <div className="flex items-center gap-2">
              <span className={`text-xs font-medium ${s.enabled ? 'text-emerald-600 dark:text-emerald-400' : 'text-stone-400'}`}>
                {s.enabled ? 'Enabled' : 'Disabled'}
              </span>
              <Toggle enabled={s.enabled} onChange={() => toggle(s)} />
            </div>
          </div>
        ))}
      </div>

      <div className="card p-5">
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">Docker image overrides</h3>
        <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
          When Docker is available, these services start real containers. Override the image to pin a version or use a
          local mirror; leave blank to use the default.
        </p>
        <div className="mt-4 grid gap-4 md:grid-cols-2">
          {DOCKER_BACKED.map((d) => {
            const key = `${d.provider}.${d.service}`
            return (
              <div key={key}>
                <label className="label" htmlFor={`img-${key}`}>
                  {providerLabel(d.provider)} / {d.service}
                </label>
                <div className="flex gap-2">
                  <input
                    id={`img-${key}`}
                    className="input font-mono text-xs"
                    placeholder={d.defaultImage}
                    value={images[key] || ''}
                    onChange={(e) => setImages((m) => ({ ...m, [key]: e.target.value }))}
                    onKeyDown={(e) => e.key === 'Enter' && saveImage(d, images[key] || '')}
                  />
                  <button type="button" className="btn-secondary shrink-0" onClick={() => saveImage(d, images[key] || '')}>
                    {saved === key ? 'Saved' : 'Save'}
                  </button>
                </div>
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )
}
