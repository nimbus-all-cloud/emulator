import { useTranslation } from 'react-i18next'
import { SUPPORTED_LANGUAGES, normalizeLanguage } from '../i18n.js'
import Dropdown from './Dropdown.jsx'

function GlobeIcon({ className = '' }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true" className={className}>
      <circle cx="12" cy="12" r="9" />
      <path d="M3.5 9h17M3.5 15h17M12 3c2.2 2.4 3.3 5.4 3.3 9s-1.1 6.6-3.3 9c-2.2-2.4-3.3-5.4-3.3-9S9.8 5.4 12 3Z" />
    </svg>
  )
}

export default function LanguageSwitcher({ className = '', compact = false }) {
  const { t, i18n } = useTranslation()
  const activeCode = normalizeLanguage(i18n.resolvedLanguage || i18n.language) || 'en'
  const options = SUPPORTED_LANGUAGES.map((language) => ({
    value: language.code,
    label: language.name,
    lang: language.code,
    short: language.short,
  }))

  return (
    <Dropdown
      value={activeCode}
      options={options}
      onChange={(code) => i18n.changeLanguage(code)}
      ariaLabel={`${t('common.selectLanguage')}: ${options.find((option) => option.value === activeCode)?.label || 'English'}`}
      title={`${t('common.language')}: ${options.find((option) => option.value === activeCode)?.label || 'English'}`}
      align="right"
      className={`w-auto ${className}`}
      triggerClassName="w-auto p-2 text-stone-500 dark:text-stone-300"
      menuClassName="w-56"
      renderValue={(active) => (
        <span className="flex items-center gap-1.5">
          <GlobeIcon className="h-4 w-4 shrink-0" />
          {!compact && (
            <span className="min-w-5 text-center text-[10px] font-semibold leading-4" aria-hidden="true">
              {active?.short}
            </span>
          )}
        </span>
      )}
      renderOption={(language) => (
        <>
          <span className="w-7 shrink-0 text-xs font-semibold text-stone-400 dark:text-stone-500">{language.short}</span>
          <span className="min-w-0 flex-1 truncate">{language.label}</span>
        </>
      )}
    />
  )
}
