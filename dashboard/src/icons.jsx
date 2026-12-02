// Inline SVG icon set (stroke style, 24x24 viewBox). No emoji anywhere.

function Svg({ children, className = 'h-5 w-5', filled = false }) {
  return (
    <svg
      className={className}
      viewBox="0 0 24 24"
      fill={filled ? 'currentColor' : 'none'}
      stroke={filled ? 'none' : 'currentColor'}
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {children}
    </svg>
  )
}

export const CloudIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M17.5 19a4.5 4.5 0 1 0-.42-8.98 6 6 0 1 0-11.06 3.3A3.5 3.5 0 0 0 6.5 19.7" transform="translate(0,-0.7)" />
    <path d="M6.5 19h11" />
  </Svg>
)

export const DollarIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M12 2v20M17 5.5H9.5a3 3 0 0 0 0 6h5a3 3 0 0 1 0 6H6" />
  </Svg>
)

export const OfflineIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M2 8.82a15 15 0 0 1 20 0M5 12.86a10 10 0 0 1 14 0M8.5 16.43a5 5 0 0 1 7 0" />
    <path d="M12 20h.01" />
    <path d="M3 3l18 18" />
  </Svg>
)

export const ShieldIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M12 22s8-3.5 8-10V5l-8-3-8 3v7c0 6.5 8 10 8 10z" />
    <path d="M9 12l2 2 4-4" />
  </Svg>
)

export const BlocksIcon = ({ className }) => (
  <Svg className={className}>
    <rect x="3" y="3" width="8" height="8" rx="1" />
    <rect x="13" y="3" width="8" height="8" rx="1" />
    <rect x="3" y="13" width="8" height="8" rx="1" />
    <path d="M17 13v4a2 2 0 0 0 2 2h2" />
  </Svg>
)

export const GithubIcon = ({ className }) => (
  <Svg className={className} filled>
    <path d="M12 .5C5.65.5.5 5.65.5 12c0 5.08 3.29 9.39 7.86 10.91.58.11.79-.25.79-.55 0-.27-.01-1.17-.02-2.12-3.2.7-3.88-1.36-3.88-1.36-.52-1.33-1.28-1.68-1.28-1.68-1.04-.71.08-.7.08-.7 1.15.08 1.76 1.19 1.76 1.19 1.03 1.75 2.69 1.25 3.34.95.1-.74.4-1.25.72-1.53-2.55-.29-5.24-1.28-5.24-5.69 0-1.26.45-2.28 1.19-3.09-.12-.29-.52-1.46.11-3.05 0 0 .97-.31 3.18 1.18a11 11 0 0 1 5.8 0c2.2-1.49 3.17-1.18 3.17-1.18.63 1.59.23 2.76.12 3.05.74.81 1.18 1.83 1.18 3.09 0 4.42-2.69 5.39-5.25 5.68.41.35.77 1.05.77 2.12 0 1.53-.01 2.76-.01 3.14 0 .3.2.67.8.55A11.51 11.51 0 0 0 23.5 12C23.5 5.65 18.35.5 12 .5z" />
  </Svg>
)

export const BookIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20V2H6.5A2.5 2.5 0 0 0 4 4.5v15z" />
    <path d="M4 19.5A2.5 2.5 0 0 0 6.5 22H20v-5" />
  </Svg>
)

export const GaugeIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M12 15l3.5-5.5" />
    <path d="M20.2 15a9 9 0 1 0-16.4 0" />
  </Svg>
)

export const SunIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
  </Svg>
)

export const MoonIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z" />
  </Svg>
)

export const DockerIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M22 12.5c-.8-.6-2-.8-3-.6-.2-1.1-.9-2-1.9-2.6l-.4-.2-.2.4c-.6 1.3-.6 2.7.2 3.9-.5.3-1.3.4-2 .4H2v1c0 1.2.5 2.4 1.3 3.2.9.9 2.3 1.4 3.9 1.4 4.1 0 7.3-1.9 8.9-5.2.7 0 1.9.1 2.6-.7 0 0 .4-.5.4-.8l-.1-.2z" />
    <path d="M3 11V9h2.5v2H3zM6.5 11V9H9v2H6.5zM10 11V9h2.5v2H10zM6.5 8V6H9v2H6.5zM10 8V6h2.5v2H10zM10 5V3h2.5v2H10z" strokeWidth="0.8" />
  </Svg>
)

export const SearchIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="11" cy="11" r="7" />
    <path d="M21 21l-4.3-4.3" />
  </Svg>
)

export const TrashIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
    <path d="M10 11v6M14 11v6" />
  </Svg>
)

export const PlusIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M12 5v14M5 12h14" />
  </Svg>
)

export const RefreshIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M21 12a9 9 0 1 1-2.64-6.36M21 3v6h-6" />
  </Svg>
)

export const UploadIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M17 8l-5-5-5 5M12 3v12" />
  </Svg>
)

export const DownloadIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3" />
  </Svg>
)

export const ChevronDownIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M6 9l6 6 6-6" />
  </Svg>
)

export const ChevronRightIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M9 6l6 6-6 6" />
  </Svg>
)

export const MenuIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M4 6h16M4 12h16M4 18h16" />
  </Svg>
)

export const XIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M18 6L6 18M6 6l12 12" />
  </Svg>
)

export const CloseIcon = XIcon

export const TopologyIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="5" cy="6" r="2.5" />
    <circle cx="19" cy="6" r="2.5" />
    <circle cx="12" cy="18" r="2.5" />
    <path d="M7 7.5l3.5 8M17 7.5l-3.5 8M7.5 6h9" />
  </Svg>
)

export const ListIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M8 6h13M8 12h13M8 18h13" />
    <path d="M3.5 6h.01M3.5 12h.01M3.5 18h.01" strokeWidth="2.5" />
  </Svg>
)

export const GridIcon = ({ className }) => (
  <Svg className={className}>
    <rect x="3" y="3" width="7" height="7" rx="1" />
    <rect x="14" y="3" width="7" height="7" rx="1" />
    <rect x="3" y="14" width="7" height="7" rx="1" />
    <rect x="14" y="14" width="7" height="7" rx="1" />
  </Svg>
)

export const ActivityIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M22 12h-4l-3 9L9 3l-3 9H2" />
  </Svg>
)

export const CostIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="12" cy="12" r="9" />
    <path d="M12 6v12M15.5 8.5h-6a2.25 2.25 0 0 0 0 4.5h5a2.25 2.25 0 0 1 0 4.5H8" />
  </Svg>
)

export const CodeIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M16 18l6-6-6-6M8 6l-6 6 6 6" />
  </Svg>
)

export const SettingsIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1 1.55V21a2 2 0 1 1-4 0v-.09a1.7 1.7 0 0 0-1.1-1.55 1.7 1.7 0 0 0-1.88.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.7 1.7 0 0 0 4.6 15a1.7 1.7 0 0 0-1.55-1H3a2 2 0 1 1 0-4h.09A1.7 1.7 0 0 0 4.64 8.9a1.7 1.7 0 0 0-.34-1.88l-.06-.06A2 2 0 1 1 7.07 4.2l.06.06a1.7 1.7 0 0 0 1.87.34h.01A1.7 1.7 0 0 0 10 3.09V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1 1.55 1.7 1.7 0 0 0 1.88-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87v.01a1.7 1.7 0 0 0 1.55 1H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.51 1z" />
  </Svg>
)

export const CopyIcon = ({ className }) => (
  <Svg className={className}>
    <rect x="9" y="9" width="12" height="12" rx="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </Svg>
)

export const CheckIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M20 6L9 17l-5-5" />
  </Svg>
)

export const ExternalIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6M15 3h6v6M10 14L21 3" />
  </Svg>
)

export const TerminalIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M4 17l6-5-6-5M12 19h8" />
  </Svg>
)

export const ZoomInIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="11" cy="11" r="8" />
    <path d="M21 21l-4.35-4.35M11 8v6M8 11h6" />
  </Svg>
)

export const ZoomOutIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="11" cy="11" r="8" />
    <path d="M21 21l-4.35-4.35M8 11h6" />
  </Svg>
)

export const ResetZoomIcon = ({ className }) => (
  <Svg className={className}>
    <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
    <path d="M3 3v5h5" />
  </Svg>
)

export const HelpCircleIcon = ({ className }) => (
  <Svg className={className}>
    <circle cx="12" cy="12" r="10" />
    <path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3M12 17h.01" />
  </Svg>
)
