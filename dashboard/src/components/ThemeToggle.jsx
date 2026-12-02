import { useTheme } from '../hooks.js'
import { MoonIcon, SunIcon } from '../icons.jsx'
import { useTranslation } from 'react-i18next'

// Dashboard theme state is persisted locally and mirrored to Nimbus settings.
export default function ThemeToggle({ className = '' }) {
  const { theme, toggle } = useTheme()
  const { t } = useTranslation()
  const label = theme === 'dark' ? t('common.switchLight') : t('common.switchDark')
  return (
    <button
      type="button"
      onClick={toggle}
      title={label}
      aria-label={label}
      className={`rounded-lg border border-stone-300 p-2 text-stone-500 transition-colors hover:bg-stone-200/60 dark:border-stone-700 dark:text-stone-300 dark:hover:bg-stone-800 ${className}`}
    >
      {theme === 'dark' ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
    </button>
  )
}
