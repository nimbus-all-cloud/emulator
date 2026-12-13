import { useState } from 'react'
import { useFeature } from '../features.jsx'
import { CloudIcon } from '../icons.jsx'
import { serviceIconPath } from '../serviceIcons.js'

export default function ServiceIcon({ provider, service, className = '' }) {
  const iconsEnabled = useFeature('dashboard_service_icons')
  const src = iconsEnabled ? serviceIconPath(provider, service) : null
  const [failedSrc, setFailedSrc] = useState(null)
  const showOfficialIcon = Boolean(src && failedSrc !== src)

  // The adjacent service name is the accessible label; this visual identifier
  // is intentionally hidden from assistive technology. A neutral tile keeps
  // the vendor-supplied colors legible in both Nimbus themes.
  return (
    <span
      aria-hidden="true"
      data-service-icon-source={showOfficialIcon ? 'datadef' : 'fallback'}
      className={`inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-stone-200 bg-white p-1.5 dark:border-stone-700 ${className}`}
    >
      {showOfficialIcon ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          draggable="false"
          className="h-full w-full object-contain"
          onError={() => setFailedSrc(src)}
        />
      ) : (
        <CloudIcon className="h-5 w-5 text-stone-500" />
      )}
    </span>
  )
}
