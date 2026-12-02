import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, asArray, providerLabel, resourceId } from '../../api.js'
import { usePolling } from '../../hooks.js'
import { useDashboard } from './DashboardLayout.jsx'
import {
  CloseIcon,
  HelpCircleIcon,
  RefreshIcon,
  ResetZoomIcon,
  TopologyIcon,
  UploadIcon,
  ZoomInIcon,
  ZoomOutIcon,
} from '../../icons.jsx'
import {
  clampTopologyPosition,
  computeBoundContainers,
  dependencyCounts,
  layoutTopology,
  normalizeTopology,
  normalizePlanGraphTopology,
  relationshipLabel,
  TOPOLOGY_NODE_HEIGHT,
  TOPOLOGY_NODE_WIDTH,
  topologyEdgeEndpoints,
  topologyEdgePath,
} from '../../topology.js'

const NODE_COLORS = { aws: '#FF9900', azure: '#0078D4', gcp: '#4285F4' }

const ACTION_BADGES = {
  create: { label: '+ create', tone: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300 border-emerald-300 dark:border-emerald-800' },
  update: { label: '~ update', tone: 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300 border-amber-300 dark:border-amber-800' },
  replace: { label: '± replace', tone: 'bg-purple-100 text-purple-800 dark:bg-purple-950 dark:text-purple-300 border-purple-300 dark:border-purple-800' },
  delete: { label: '− delete', tone: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300 border-red-300 dark:border-red-800' },
  'no-op': { label: '= no-op', tone: 'bg-stone-100 text-stone-600 dark:bg-stone-800 dark:text-stone-300 border-stone-200 dark:border-stone-700' },
  read: { label: '→ read', tone: 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300 border-blue-300 dark:border-blue-800' },
}

// Maps Terraform resource types to architecture iconography & color blocks
function getResourceVisual(type) {
  const t = String(type || '').toLowerCase()
  if (t.includes('iam') || t.includes('user') || t.includes('group_membership') || t.includes('role')) {
    return { glyph: '#glyph-key', bg: '#ef4444' } // Red
  }
  if (t.includes('security_group') || t.includes('firewall')) {
    return { glyph: '#glyph-shield', bg: '#ef4444' } // Red Shield
  }
  if (t.includes('subnet')) {
    return { glyph: '#glyph-lock', bg: '#10b981' } // Green Lock
  }
  if (t.includes('nat_gateway') || t.includes('vpn_gateway') || t.includes('internet_gateway')) {
    return { glyph: '#glyph-cloud', bg: '#8b5cf6' } // Purple Gateway
  }
  if (t.includes('route')) {
    return { glyph: '#glyph-route', bg: '#8b5cf6' } // Purple Route Table / Route
  }
  if (t.includes('vpc') || t.includes('availability_zone')) {
    return { glyph: '#glyph-cloud', bg: '#6366f1' } // Indigo Cloud
  }
  if (t.includes('eip') || t.includes('elastic_ip') || t.includes('ip')) {
    return { glyph: '#glyph-ip', bg: '#f97316' } // Orange IP
  }
  if (t.includes('instance') || t.includes('ec2') || t.includes('autoscaling') || t.includes('cluster')) {
    return { glyph: '#glyph-server', bg: '#f59e0b' } // Amber Server
  }
  if (t.includes('file') || t.includes('s3') || t.includes('bucket')) {
    return { glyph: '#glyph-file', bg: '#334155' } // Slate File
  }
  return { glyph: '#glyph-cloud', bg: '#64748b' }
}

function truncate(value, limit, fallback = 'Unnamed resource') {
  const text = String(value || fallback)
  return text.length > limit ? `${text.slice(0, limit - 1)}…` : text
}

function ConnectionList({ title, edges, selectedID, nodeByID, onSelect, incoming = false }) {
  const { t } = useTranslation()
  if (!edges.length) return null
  return (
    <section className="mt-5">
      <div className="mb-2 flex items-center justify-between">
        <p className="label mb-0">{title}</p>
        <span className="rounded-full bg-stone-100 px-2 py-0.5 text-xs font-medium text-stone-600 dark:bg-stone-800 dark:text-stone-300">
          {edges.length}
        </span>
      </div>
      <ul className="space-y-2">
        {edges.map((edge) => {
          const otherID = incoming ? edge.from : edge.to
          const other = nodeByID.get(otherID)
          const verb = relationshipLabel(edge.type)
          const sentence = t(incoming ? 'topology.incomingSentence' : 'topology.outgoingSentence', {
            relationship: verb,
            name: other?.name || otherID,
          })
          return (
            <li key={edge.id}>
              <button
                type="button"
                className="w-full rounded-lg border border-stone-200 bg-stone-50 px-3 py-2 text-left transition-colors hover:border-amber-400 hover:bg-amber-50 dark:border-stone-700 dark:bg-stone-950/60 dark:hover:border-amber-700 dark:hover:bg-amber-950/30"
                onClick={() => onSelect(otherID)}
                title={otherID}
              >
                <span className="flex items-center gap-2">
                  <span className="truncate text-sm font-medium text-stone-800 dark:text-stone-100">
                    {other?.name || otherID}
                  </span>
                  <span className="ml-auto shrink-0 rounded bg-stone-200 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-stone-600 dark:bg-stone-800 dark:text-stone-300">
                    {edge.type}
                  </span>
                </span>
                <span className="mt-1 block text-xs leading-4 text-stone-500 dark:text-stone-400">{sentence}</span>
                <span className="sr-only">{t('topology.selectConnected', { id: selectedID })}</span>
              </button>
            </li>
          )
        })}
      </ul>
    </section>
  )
}

export default function Topology() {
  const { t } = useTranslation()
  const { provider } = useDashboard()
  const [sourceMode, setSourceMode] = useState('live') // 'live' or 'plan'
  const [resources, setResources] = useState([])
  const [links, setLinks] = useState([])
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [selectedID, setSelectedID] = useState(null)
  const [manualPositions, setManualPositions] = useState(() => new Map())
  const [showGuideModal, setShowGuideModal] = useState(false)
  const [planFeatureEnabled, setPlanFeatureEnabled] = useState(() => {
    // Check localStorage override first, then Vite env flag (default true)
    try {
      const stored = localStorage.getItem('nimbus_feature_terraform_plan')
      if (stored !== null) return stored === '1' || stored === 'true'
    } catch {
      /* ignore */
    }
    return import.meta.env.VITE_FEATURE_TERRAFORM_PLAN !== 'false' && import.meta.env.VITE_FEATURE_TERRAFORM_PLAN !== '0'
  })

  // Synchronize planFeatureEnabled from settings endpoint if configured
  useEffect(() => {
    let cancelled = false
    api('/api/v1/settings')
      .then((res) => {
        if (cancelled) return
        const s = res?.settings || {}
        if (s.feature_terraform_plan !== undefined) {
          setPlanFeatureEnabled(Boolean(s.feature_terraform_plan))
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [])

  // If feature flag is disabled, ensure mode falls back to live
  useEffect(() => {
    if (!planFeatureEnabled && sourceMode === 'plan') {
      setSourceMode('live')
    }
  }, [planFeatureEnabled, sourceMode])

  // Plan topology state
  const [planGraph, setPlanGraph] = useState(null)
  const [planFileName, setPlanFileName] = useState('')
  const [planLoading, setPlanLoading] = useState(false)
  const [planError, setPlanError] = useState('')

  // Zoom & Pan state
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [isPanning, setIsPanning] = useState(false)
  const panStartRef = useRef({ x: 0, y: 0 })

  const svgRef = useRef(null)
  const containerRef = useRef(null)
  const dragRef = useRef(null)
  const fileInputRef = useRef(null)

  const load = useCallback(() => {
    if (sourceMode !== 'live') return Promise.resolve()
    const params = provider !== 'all' ? `?provider=${provider}` : ''
    setLoading(true)
    return Promise.all([api(`/api/v1/resources${params}`), api('/api/v1/links')])
      .then(([resData, linkData]) => {
        setResources(asArray(resData))
        setLinks(asArray(linkData))
        setError('')
      })
      .catch((loadError) => setError(loadError.message))
      .finally(() => setLoading(false))
  }, [provider, sourceMode])
  usePolling(load, 20000, [provider, sourceMode])

  // Handle plan or state file upload
  const handlePlanUpload = useCallback(async (event) => {
    const file = event.target.files?.[0]
    if (!file) return
    setPlanFileName(file.name)
    setPlanLoading(true)
    setPlanError('')
    try {
      const text = await file.text()
      const data = JSON.parse(text)

      // Detect if user uploaded a terraform.tfstate or plan JSON
      const isStateFile = Boolean(data.resources && Array.isArray(data.resources) && data.version !== undefined)

      if (isStateFile) {
        // Convert Terraform state file directly to graph representation
        const stateNodes = []
        const directEdges = []
        for (const r of data.resources) {
          if (r.mode === 'data' && (!r.instances || r.instances.length === 0)) continue
          const mod = r.module ? `${r.module}.` : ''
          const address = `${mod}${r.type}.${r.name}`
          const inst = r.instances?.[0] || {}
          const attrs = inst.attributes || {}
          stateNodes.push({
            id: address,
            address,
            name: attrs.tags?.Name || attrs.name || r.name,
            type: r.type,
            service: r.type.split('_')[1] || 'custom',
            provider: (r.provider || '').includes('aws') ? 'aws' : 'custom',
            action: 'create',
            values: attrs,
            dependencies: Array.isArray(inst.dependencies) ? inst.dependencies : [],
          })
        }

        const nodeMap = new Map()
        for (const n of stateNodes) {
          nodeMap.set(n.id, n)
          nodeMap.set(n.address, n)
          if (n.values?.id) nodeMap.set(String(n.values.id), n)
          if (n.values?.arn) nodeMap.set(String(n.values.arn), n)
          if (n.name) nodeMap.set(n.name, n)
        }

        for (const n of stateNodes) {
          for (const dep of n.dependencies) {
            const target = nodeMap.get(dep)
            if (target && target.id !== n.id) {
              directEdges.push({
                id: `${n.id}->${target.id}-depends`,
                from: n.id,
                to: target.id,
                type: 'depends_on',
              })
            }
          }
        }

        setPlanGraph({
          nodes: stateNodes,
          edges: directEdges,
          summary: {
            total: stateNodes.length,
            create: stateNodes.length,
            update: 0,
            delete: 0,
            edges: directEdges.length,
          },
        })
      } else {
        const res = await api('/api/v1/terraform/plan-graph', {
          method: 'POST',
          body: data,
        })
        setPlanGraph(res)
      }

      setSourceMode('plan')
      setManualPositions(new Map())
      setZoom(1)
      setPan({ x: 0, y: 0 })
      setSelectedID(null)
    } catch (err) {
      setPlanError(err instanceof Error ? err.message : String(err))
    } finally {
      setPlanLoading(false)
      if (fileInputRef.current) fileInputRef.current.value = ''
    }
  }, [])

  // Graph construction
  const liveRawNodes = useMemo(() => resources.map((resource) => ({ ...resource, id: resourceId(resource) })), [resources])
  const liveGraph = useMemo(() => normalizeTopology(liveRawNodes, links), [liveRawNodes, links])
  const planNormalizedGraph = useMemo(() => (planGraph ? normalizePlanGraphTopology(planGraph) : { nodes: [], edges: [] }), [planGraph])

  const graph = sourceMode === 'plan' ? planNormalizedGraph : liveGraph
  const { nodes, edges } = graph

  const nodeByID = useMemo(() => new Map(nodes.map((node) => [node.id, node])), [nodes])
  const automaticLayout = useMemo(() => layoutTopology(nodes, edges), [nodes, edges])

  const positions = useMemo(() => {
    const next = new Map(automaticLayout.positions)
    for (const [id, point] of manualPositions) {
      if (!nodeByID.has(id)) continue
      next.set(id, clampTopologyPosition(point, automaticLayout.width, automaticLayout.height))
    }
    return next
  }, [automaticLayout, manualPositions, nodeByID])

  // Bound Architecture Containers (VPC, AZ, Subnet, Autoscaling Groups)
  const boundContainers = useMemo(
    () => computeBoundContainers(nodes, positions),
    [nodes, positions]
  )

  const counts = useMemo(() => dependencyCounts(nodes, edges), [nodes, edges])
  const degreeByID = useMemo(() => {
    const degrees = new Map(nodes.map((node) => [node.id, 0]))
    for (const edge of edges) {
      degrees.set(edge.from, (degrees.get(edge.from) || 0) + 1)
      degrees.set(edge.to, (degrees.get(edge.to) || 0) + 1)
    }
    return degrees
  }, [nodes, edges])

  const selected = selectedID ? nodeByID.get(selectedID) || null : null
  const selectedEdges = useMemo(
    () => (selected ? edges.filter((edge) => edge.from === selected.id || edge.to === selected.id) : []),
    [selected, edges]
  )
  const outgoingEdges = useMemo(
    () => (selected ? selectedEdges.filter((edge) => edge.from === selected.id) : []),
    [selected, selectedEdges]
  )
  const incomingEdges = useMemo(
    () => (selected ? selectedEdges.filter((edge) => edge.to === selected.id) : []),
    [selected, selectedEdges]
  )
  const relatedIDs = useMemo(() => {
    const ids = new Set(selected ? [selected.id] : [])
    for (const edge of selectedEdges) {
      ids.add(edge.from)
      ids.add(edge.to)
    }
    return ids
  }, [selected, selectedEdges])
  const movedCount = [...manualPositions.keys()].filter((id) => nodeByID.has(id)).length

  useEffect(() => {
    if (selectedID && !nodeByID.has(selectedID)) setSelectedID(null)
  }, [nodeByID, selectedID])

  // Coordinate transforms accounting for zoom and pan
  const graphPoint = useCallback(
    (event) => {
      const svg = svgRef.current
      if (!svg) return { x: 0, y: 0 }
      const rect = svg.getBoundingClientRect()
      const clientX = event.clientX - rect.left
      const clientY = event.clientY - rect.top
      return {
        x: (clientX - pan.x) / zoom * (automaticLayout.width / rect.width),
        y: (clientY - pan.y) / zoom * (automaticLayout.height / rect.height),
      }
    },
    [automaticLayout.height, automaticLayout.width, pan, zoom]
  )

  const handleWheel = useCallback((event) => {
    if (event.ctrlKey || event.metaKey || event.shiftKey) {
      event.preventDefault()
      const zoomFactor = event.deltaY < 0 ? 1.15 : 0.85
      setZoom((z) => Math.min(3.5, Math.max(0.3, Number((z * zoomFactor).toFixed(2)))))
    }
  }, [])

  const zoomIn = () => setZoom((z) => Math.min(3.5, Number((z + 0.2).toFixed(2))))
  const zoomOut = () => setZoom((z) => Math.max(0.3, Number((z - 0.2).toFixed(2))))
  const resetView = () => {
    setZoom(1)
    setPan({ x: 0, y: 0 })
    setManualPositions(new Map())
  }

  // Canvas background panning
  const startCanvasPan = useCallback((event) => {
    if (event.target !== svgRef.current && event.target.id !== 'topology-bg') return
    if (event.button !== 0) return
    setIsPanning(true)
    panStartRef.current = {
      clientX: event.clientX,
      clientY: event.clientY,
      panX: pan.x,
      panY: pan.y,
    }
    event.currentTarget.setPointerCapture?.(event.pointerId)
  }, [pan])

  const moveCanvasPan = useCallback((event) => {
    if (!isPanning) return
    const dx = event.clientX - panStartRef.current.clientX
    const dy = event.clientY - panStartRef.current.clientY
    setPan({
      x: panStartRef.current.panX + dx,
      y: panStartRef.current.panY + dy,
    })
  }, [isPanning])

  const endCanvasPan = useCallback((event) => {
    if (!isPanning) return
    setIsPanning(false)
    event.currentTarget?.releasePointerCapture?.(event.pointerId)
  }, [isPanning])

  // Dragging individual nodes
  const startDrag = useCallback(
    (event, node) => {
      if (event.button !== undefined && event.button !== 0) return
      event.stopPropagation()
      const current = positions.get(node.id)
      if (!current) return
      const pointer = graphPoint(event)
      dragRef.current = {
        id: node.id,
        pointerID: event.pointerId,
        offsetX: pointer.x - current.x,
        offsetY: pointer.y - current.y,
        startClientX: event.clientX,
        startClientY: event.clientY,
        moved: false,
      }
      event.currentTarget.setPointerCapture?.(event.pointerId)
      event.currentTarget.focus?.()
      setSelectedID(node.id)
    },
    [graphPoint, positions]
  )

  const moveDrag = useCallback(
    (event) => {
      const drag = dragRef.current
      if (!drag || drag.pointerID !== event.pointerId) return
      event.stopPropagation()
      if (!drag.moved) {
        const distance = Math.hypot(event.clientX - drag.startClientX, event.clientY - drag.startClientY)
        if (distance < 3) return
        drag.moved = true
      }
      const pointer = graphPoint(event)
      const nextPoint = clampTopologyPosition(
        { x: pointer.x - drag.offsetX, y: pointer.y - drag.offsetY },
        automaticLayout.width,
        automaticLayout.height
      )
      setManualPositions((current) => {
        const next = new Map(current)
        next.set(drag.id, nextPoint)
        return next
      })
    },
    [automaticLayout.height, automaticLayout.width, graphPoint]
  )

  const endDrag = useCallback((event) => {
    const drag = dragRef.current
    if (!drag || drag.pointerID !== event.pointerId) return
    event.stopPropagation()
    event.currentTarget.releasePointerCapture?.(event.pointerId)
    dragRef.current = null
  }, [])

  const moveWithKeyboard = useCallback(
    (event, node) => {
      const deltas = {
        ArrowLeft: [-16, 0],
        ArrowRight: [16, 0],
        ArrowUp: [0, -16],
        ArrowDown: [0, 16],
      }
      if (event.key === 'Enter' || event.key === ' ') {
        setSelectedID(node.id)
        event.preventDefault()
        return
      }
      if (event.key === 'Escape') {
        setSelectedID(null)
        event.preventDefault()
        return
      }
      const delta = deltas[event.key]
      if (!delta) return
      const current = positions.get(node.id)
      if (!current) return
      setManualPositions((stored) => {
        const next = new Map(stored)
        next.set(
          node.id,
          clampTopologyPosition(
            { x: current.x + delta[0], y: current.y + delta[1] },
            automaticLayout.width,
            automaticLayout.height
          )
        )
        return next
      })
      setSelectedID(node.id)
      event.preventDefault()
    },
    [automaticLayout.height, automaticLayout.width, positions]
  )

  const resetNode = useCallback((id) => {
    setManualPositions((current) => {
      if (!current.has(id)) return current
      const next = new Map(current)
      next.delete(id)
      return next
    })
  }, [])

  return (
    <div className="space-y-4">
      {/* Top control bar */}
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <div className="flex flex-wrap items-center gap-3">
            <h2 className="text-lg font-bold text-stone-900 dark:text-stone-100">
              {sourceMode === 'plan' ? 'Architecture Diagram (Terraform State / Plan)' : 'Architecture Diagram (Runtime Infrastructure)'}
            </h2>
            {planFeatureEnabled && (
              <div className="inline-flex rounded-lg border border-stone-200 bg-stone-100 p-0.5 dark:border-stone-800 dark:bg-stone-900">
                <button
                  type="button"
                  onClick={() => setSourceMode('live')}
                  className={`rounded-md px-3 py-1 text-xs font-medium transition-colors ${sourceMode === 'live' ? 'bg-white text-stone-900 shadow-sm dark:bg-stone-800 dark:text-stone-100' : 'text-stone-600 hover:text-stone-900 dark:text-stone-400 dark:hover:text-stone-200'}`}
                >
                  Live resources
                </button>
                <button
                  type="button"
                  onClick={() => {
                    if (planGraph) setSourceMode('plan')
                    else fileInputRef.current?.click()
                  }}
                  className={`flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium transition-colors ${sourceMode === 'plan' ? 'bg-white text-stone-900 shadow-sm dark:bg-stone-800 dark:text-stone-100' : 'text-stone-600 hover:text-stone-900 dark:text-stone-400 dark:hover:text-stone-200'}`}
                >
                  <span>Terraform Plan / State</span>
                  {planGraph && <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />}
                </button>
              </div>
            )}
          </div>

          <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-stone-600 dark:text-stone-400">
            <span className="font-semibold text-stone-800 dark:text-stone-200">
              {nodes.length} {nodes.length === 1 ? 'resource' : 'resources'}
            </span>
            <span aria-hidden="true" className="text-stone-300 dark:text-stone-700">•</span>
            <span>{edges.length} {edges.length === 1 ? 'connection' : 'connections'}</span>
            <span aria-hidden="true" className="text-stone-300 dark:text-stone-700">•</span>
            <span>{counts.isolated} independent</span>
            {boundContainers.length > 0 && (
              <>
                <span aria-hidden="true" className="text-stone-300 dark:text-stone-700">•</span>
                <span className="font-medium text-indigo-600 dark:text-indigo-400">
                  {boundContainers.length} boundaries (VPC / AZ / Subnets)
                </span>
              </>
            )}
            {sourceMode === 'plan' && planGraph?.summary && (
              <>
                <span aria-hidden="true" className="text-stone-300 dark:text-stone-700">•</span>
                <span className="text-emerald-600 dark:text-emerald-400 font-medium">+{planGraph.summary.create || 0} create</span>
                <span className="text-amber-600 font-medium">~{planGraph.summary.update || 0} update</span>
                <span className="text-red-600 font-medium">−{planGraph.summary.delete || 0} delete</span>
              </>
            )}
          </div>
        </div>

        {/* Action buttons, Zoom Controls & How to Read toggle */}
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {planFeatureEnabled && (
            <>
              <input
                ref={fileInputRef}
                type="file"
                accept=".json,application/json"
                className="hidden"
                onChange={handlePlanUpload}
              />
              <button
                type="button"
                className="btn-secondary"
                onClick={() => fileInputRef.current?.click()}
                disabled={planLoading}
                title="Upload a terraform.tfstate or terraform show -json plan file to visualize its graph"
              >
                <UploadIcon className="h-4 w-4" />
                {planFileName ? `Change File (${truncate(planFileName, 14)})` : 'Upload State / Plan JSON'}
              </button>
            </>
          )}

          {/* Zoom controls */}
          <div className="inline-flex items-center rounded-lg border border-stone-200 bg-white p-0.5 shadow-sm dark:border-stone-800 dark:bg-stone-900">
            <button
              type="button"
              className="rounded p-1.5 text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:text-stone-400 dark:hover:bg-stone-800 dark:hover:text-stone-100"
              onClick={zoomOut}
              title="Zoom out"
            >
              <ZoomOutIcon className="h-4 w-4" />
            </button>
            <span className="px-2 font-mono text-xs text-stone-500 tabular-nums">
              {Math.round(zoom * 100)}%
            </span>
            <button
              type="button"
              className="rounded p-1.5 text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:text-stone-400 dark:hover:bg-stone-800 dark:hover:text-stone-100"
              onClick={zoomIn}
              title="Zoom in"
            >
              <ZoomInIcon className="h-4 w-4" />
            </button>
            <button
              type="button"
              className="border-l border-stone-200 p-1.5 text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:border-stone-800 dark:text-stone-400 dark:hover:bg-stone-800 dark:hover:text-stone-100"
              onClick={resetView}
              title="Reset zoom, pan, and layout"
            >
              <ResetZoomIcon className="h-4 w-4" />
            </button>
          </div>

          <button
            type="button"
            className="btn-secondary"
            onClick={() => setManualPositions(new Map())}
            disabled={movedCount === 0}
            title={t('topology.autoLayoutTitle')}
          >
            {t('topology.autoLayout')}{movedCount ? ` (${movedCount})` : ''}
          </button>
          {sourceMode === 'live' && (
            <button type="button" className="btn-secondary" onClick={load} disabled={loading}>
              <RefreshIcon className={`h-4 w-4 ${loading ? 'animate-spin' : ''}`} />
              {t('common.refresh')}
            </button>
          )}

          {/* Relocated How to Read Guide toggle */}
          <button
            type="button"
            className="btn-secondary text-stone-600 hover:text-stone-900 dark:text-stone-300"
            onClick={() => setShowGuideModal(true)}
            title="How to read the diagram"
          >
            <HelpCircleIcon className="h-4 w-4" />
            <span>Guide</span>
          </button>
        </div>
      </div>

      {planError && (
        <div role="alert" className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          Failed to parse plan JSON: {planError}
        </div>
      )}

      {error && sourceMode === 'live' && (
        <div role="alert" className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      {/* Main diagram layout: full width canvas when nothing selected, sidebar slides in when node selected */}
      <div className={`grid gap-4 ${selected ? 'xl:grid-cols-[minmax(0,1fr)_340px]' : 'grid-cols-1'}`}>
        {/* Interactive SVG Canvas */}
        <div
          ref={containerRef}
          className="card relative min-w-0 overflow-hidden"
          onWheel={handleWheel}
        >
          {nodes.length === 0 ? (
            <div className="flex flex-col items-center justify-center px-6 py-24 text-center">
              <TopologyIcon className="h-10 w-10 text-stone-300 dark:text-stone-600" />
              <h3 className="mt-4 font-semibold text-stone-900 dark:text-stone-100">
                {sourceMode === 'plan' ? 'No resources in plan' : t('topology.emptyTitle')}
              </h3>
              <p className="mt-2 max-w-sm text-sm text-stone-500 dark:text-stone-400">
                {sourceMode === 'plan'
                  ? 'Upload a JSON plan file exported with "terraform show -json <planfile>" to visualize its resources graph and inter-resource references.'
                  : t('topology.emptyBody')}
              </p>
              {sourceMode !== 'plan' && (
                <button
                  type="button"
                  className="btn-primary mt-4"
                  onClick={() => fileInputRef.current?.click()}
                >
                  <UploadIcon className="h-4 w-4" />
                  Upload Plan JSON
                </button>
              )}
            </div>
          ) : (
            <div className="relative max-h-[82vh] overflow-hidden bg-stone-50/70 dark:bg-stone-950/60">
              {/* Floating pan/zoom help hint */}
              <div className="pointer-events-none absolute bottom-3 left-3 z-10 rounded-md bg-stone-900/80 px-2.5 py-1 text-[11px] text-white backdrop-blur">
                <span>Pan: Click & drag canvas • Zoom: Pinch / Scroll • Click cards for inspector</span>
              </div>

              {/* Watermark branding */}
              <div className="pointer-events-none absolute bottom-3 right-4 z-10 text-right opacity-60">
                <span className="text-[10px] font-bold tracking-wider uppercase text-stone-400">Nimbus Architecture Topology</span>
              </div>

              <svg
                ref={svgRef}
                viewBox={`0 0 ${automaticLayout.width} ${automaticLayout.height}`}
                className={`block h-auto w-full min-w-[800px] select-none ${isPanning ? 'cursor-grabbing' : 'cursor-grab'}`}
                role="group"
                aria-label={t('topology.graphLabel')}
                onPointerDown={startCanvasPan}
                onPointerMove={moveCanvasPan}
                onPointerUp={endCanvasPan}
                onPointerCancel={endCanvasPan}
              >
                <desc>{t('topology.graphDescription')}</desc>
                <defs>
                  {/* Subtle dot grid pattern */}
                  <pattern id="topology-grid" width="24" height="24" patternUnits="userSpaceOnUse">
                    <circle cx="2" cy="2" r="1" className="fill-stone-300 dark:fill-stone-800" />
                  </pattern>

                  {/* High contrast sharp arrowheads */}
                  <marker id="topology-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="11" markerHeight="11" orient="auto-start-reverse">
                    <path d="M 0 1.5 L 9 5 L 0 8.5 z" className="fill-stone-500 dark:fill-stone-400 stroke-stone-500 dark:stroke-stone-400" strokeWidth="0.5" />
                  </marker>
                  <marker id="topology-arrow-active" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="12" markerHeight="12" orient="auto-start-reverse">
                    <path d="M 0 1.5 L 9 5 L 0 8.5 z" className="fill-amber-600 dark:fill-amber-400 stroke-amber-600 dark:stroke-amber-400" strokeWidth="0.5" />
                  </marker>

                  <filter id="topology-shadow" x="-20%" y="-30%" width="140%" height="170%">
                    <feDropShadow dx="0" dy="2" stdDeviation="3" floodColor="#0f172a" floodOpacity="0.08" />
                  </filter>

                  {/* Resource Icon Glyphs */}
                  <g id="glyph-key">
                    <circle cx="9" cy="9" r="4" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <path d="M12 12 L19 19 M16 16 L18 14 M17 19 L19 17" fill="none" stroke="#fff" strokeWidth="1.8" strokeLinecap="round" />
                  </g>
                  <g id="glyph-shield">
                    <path d="M12 3 L5 6 V12 C5 17 12 21 12 21 C12 21 19 17 19 12 V6 Z" fill="none" stroke="#fff" strokeWidth="1.8" />
                  </g>
                  <g id="glyph-lock">
                    <rect x="6" y="10" width="12" height="10" rx="2" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <path d="M9 10 V7 a3 3 0 0 1 6 0 v3" fill="none" stroke="#fff" strokeWidth="1.8" />
                  </g>
                  <g id="glyph-route">
                    <circle cx="6" cy="18" r="2.5" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <circle cx="18" cy="6" r="2.5" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <path d="M8.5 18 H13 a3 3 0 0 0 3 -3 V8.5" fill="none" stroke="#fff" strokeWidth="1.8" strokeLinecap="round" />
                  </g>
                  <g id="glyph-cloud">
                    <path d="M6 18 a3.5 3.5 0 0 1 0 -7 a5 5 0 0 1 9.5 -1.5 a4 4 0 0 1 2.5 7.5 Z" fill="none" stroke="#fff" strokeWidth="1.8" />
                  </g>
                  <g id="glyph-ip">
                    <circle cx="7" cy="12" r="3" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <circle cx="17" cy="12" r="3" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <path d="M10 12 H14" fill="none" stroke="#fff" strokeWidth="1.8" />
                  </g>
                  <g id="glyph-file">
                    <path d="M6 3 H14 L18 7 V21 H6 Z" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <path d="M14 3 V7 H18" fill="none" stroke="#fff" strokeWidth="1.8" />
                  </g>
                  <g id="glyph-server">
                    <rect x="4" y="4" width="16" height="6" rx="1.5" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <rect x="4" y="14" width="16" height="6" rx="1.5" fill="none" stroke="#fff" strokeWidth="1.8" />
                    <circle cx="7" cy="7" r="1" fill="#fff" />
                    <circle cx="7" cy="17" r="1" fill="#fff" />
                  </g>
                </defs>

                {/* Canvas background for panning */}
                <rect
                  id="topology-bg"
                  width={automaticLayout.width}
                  height={automaticLayout.height}
                  fill="url(#topology-grid)"
                  onPointerDown={() => setSelectedID(null)}
                />

                {/* Scaled and panned viewport container */}
                <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
                  {/* Bound Architecture Containers (VPC, AZ, Subnet, ASG) */}
                  {boundContainers.map((container) => {
                    const isVpc = container.type === 'vpc'
                    const isAz = container.type === 'az'
                    const isSubnet = container.type === 'subnet'
                    const isAsg = container.type === 'asg'

                    const fillTone = isVpc
                      ? 'fill-indigo-50/15 dark:fill-indigo-950/10'
                      : isAz
                      ? 'fill-purple-50/15 dark:fill-purple-950/10'
                      : isSubnet
                      ? 'fill-emerald-50/20 dark:fill-emerald-950/15'
                      : 'fill-amber-50/15 dark:fill-amber-950/10'

                    const strokeTone = isVpc
                      ? 'stroke-indigo-400 dark:stroke-indigo-600'
                      : isAz
                      ? 'stroke-purple-400 dark:stroke-purple-600'
                      : isSubnet
                      ? 'stroke-emerald-400 dark:stroke-emerald-600'
                      : 'stroke-amber-400 dark:stroke-amber-600'

                    return (
                      <g key={container.id} className="pointer-events-none">
                        <rect
                          x={container.x}
                          y={container.y}
                          width={container.width}
                          height={container.height}
                          rx={isVpc ? 18 : isAz ? 14 : 10}
                          className={`${fillTone} ${strokeTone}`}
                          strokeWidth={isVpc ? 1.75 : 1.25}
                          strokeDasharray={container.strokeDash}
                        />
                        {/* Container Header Badge & Title in corner */}
                        <g transform={`translate(${container.x + 14}, ${container.y + 16})`}>
                          <rect
                            x="0"
                            y="-11"
                            width={container.badge.length * 7 + 14}
                            height="16"
                            rx="4"
                            fill={container.color}
                            fillOpacity="0.18"
                            stroke={container.color}
                            strokeWidth="1"
                          />
                          <text
                            x={container.badge.length * 3.5 + 7}
                            y="1"
                            textAnchor="middle"
                            fontSize="9"
                            fontWeight="700"
                            fill={container.color}
                          >
                            {container.badge}
                          </text>
                          <text
                            x={container.badge.length * 7 + 22}
                            y="2"
                            fontSize="11"
                            fontWeight="600"
                            className="fill-stone-700 dark:fill-stone-300"
                          >
                            {container.title}
                          </text>
                        </g>
                      </g>
                    )
                  })}

                  {/* Bezier Edges */}
                  {edges.map((edge) => {
                    const from = positions.get(edge.from)
                    const to = positions.get(edge.to)
                    if (!from || !to) return null
                    const line = topologyEdgeEndpoints(from, to)
                    const curvePath = topologyEdgePath(line)
                    const active = Boolean(selected && (edge.from === selected.id || edge.to === selected.id))
                    const dim = Boolean(selected && !active)
                    const label = relationshipLabel(edge.type)
                    const middleX = (line.x1 + line.x2) / 2
                    const middleY = (line.y1 + line.y2) / 2
                    const labelWidth = Math.max(54, label.length * 6.2 + 16)
                    return (
                      <g key={edge.id} opacity={dim ? 0.16 : 1} className="transition-opacity">
                        <path
                          d={curvePath}
                          fill="none"
                          className={active ? 'stroke-amber-600 dark:stroke-amber-400' : 'stroke-stone-400 dark:stroke-stone-500'}
                          strokeWidth={active ? 2.5 : 1.75}
                          markerEnd={active ? 'url(#topology-arrow-active)' : 'url(#topology-arrow)'}
                        />
                        {/* Port Connector Handles on card boundaries */}
                        <circle cx={line.x1} cy={line.y1} r="3.5" className={active ? 'fill-amber-600' : 'fill-stone-400 dark:fill-stone-500'} />
                        <circle cx={line.x2} cy={line.y2} r="3.5" className={active ? 'fill-amber-600' : 'fill-stone-400 dark:fill-stone-500'} />
                        <g transform={`translate(${middleX},${middleY})`}>
                          <rect
                            x={-labelWidth / 2}
                            y="-9"
                            width={labelWidth}
                            height="18"
                            rx="9"
                            className={active ? 'fill-amber-50 stroke-amber-400 dark:fill-amber-950 dark:stroke-amber-600' : 'fill-white stroke-stone-300 dark:fill-stone-900 dark:stroke-stone-600 shadow-sm'}
                          />
                          <text
                            y="3.5"
                            textAnchor="middle"
                            fontSize="9.5"
                            fontWeight="600"
                            className={active ? 'fill-amber-800 dark:fill-amber-300' : 'fill-stone-600 dark:fill-stone-300'}
                          >
                            {label}
                          </text>
                        </g>
                      </g>
                    )
                  })}

                  {/* Resource Nodes */}
                  {nodes.map((node) => {
                    const point = positions.get(node.id)
                    if (!point) return null
                    const connectionCount = degreeByID.get(node.id) || 0
                    const isSelected = selected?.id === node.id
                    const dim = Boolean(selected && !relatedIDs.has(node.id))
                    const isMoved = manualPositions.has(node.id)
                    const actionBadge = ACTION_BADGES[node.action]
                    const visual = getResourceVisual(node.type)

                    return (
                      <g
                        key={node.id}
                        transform={`translate(${point.x},${point.y})`}
                        className="cursor-grab outline-none transition-opacity active:cursor-grabbing"
                        opacity={dim ? 0.25 : 1}
                        role="button"
                        tabIndex="0"
                        aria-label={`${providerLabel(node.provider)} ${node.service} ${node.type} ${node.name}; ${t('topology.connections', { count: connectionCount })}. ${t('topology.drag')}`}
                        aria-pressed={isSelected}
                        style={{ touchAction: 'none' }}
                        onPointerDown={(event) => startDrag(event, node)}
                        onPointerMove={moveDrag}
                        onPointerUp={endDrag}
                        onPointerCancel={endDrag}
                        onKeyDown={(event) => moveWithKeyboard(event, node)}
                        onDoubleClick={() => resetNode(node.id)}
                      >
                        <title>{`${node.id}\n${t('topology.connections', { count: connectionCount })}\n${t('topology.nodeTitle')}`}</title>
                        
                        {/* Selection highlight border */}
                        {isSelected && (
                          <rect
                            x={-TOPOLOGY_NODE_WIDTH / 2 - 4}
                            y={-TOPOLOGY_NODE_HEIGHT / 2 - 4}
                            width={TOPOLOGY_NODE_WIDTH + 8}
                            height={TOPOLOGY_NODE_HEIGHT + 8}
                            rx="14"
                            fill="none"
                            className="stroke-amber-500 dark:stroke-amber-400"
                            strokeWidth="2"
                          />
                        )}

                        {/* Node Card Base */}
                        <rect
                          x={-TOPOLOGY_NODE_WIDTH / 2}
                          y={-TOPOLOGY_NODE_HEIGHT / 2}
                          width={TOPOLOGY_NODE_WIDTH}
                          height={TOPOLOGY_NODE_HEIGHT}
                          rx="10"
                          className="fill-white stroke-stone-200 dark:fill-stone-900 dark:stroke-stone-700"
                          strokeWidth="1.25"
                          filter="url(#topology-shadow)"
                        />

                        {/* Colored Icon Badge Block on Left */}
                        <g transform={`translate(${-TOPOLOGY_NODE_WIDTH / 2 + 14}, ${-13})`}>
                          <rect
                            x="0"
                            y="0"
                            width="26"
                            height="26"
                            rx="6"
                            fill={visual.bg}
                          />
                          <use href={visual.glyph} x="1" y="1" />
                        </g>

                        {/* Resource Name / Identifier (Bold title) */}
                        <text
                          x={-TOPOLOGY_NODE_WIDTH / 2 + 48}
                          y="-2"
                          fontSize="11.5"
                          fontWeight="700"
                          className="fill-stone-900 dark:fill-stone-100"
                        >
                          {truncate(node.name, 19, t('topology.unnamed'))}
                        </text>

                        {/* Resource Type Subtitle (e.g. aws_iam_user, aws_route) */}
                        <text
                          x={-TOPOLOGY_NODE_WIDTH / 2 + 48}
                          y="13"
                          fontSize="9.5"
                          fontFamily="ui-monospace, monospace"
                          className="fill-stone-500 dark:fill-stone-400"
                        >
                          {truncate(node.type, 22)}
                        </text>

                        {/* Plan action indicator pill if in plan mode */}
                        {sourceMode === 'plan' && actionBadge && (
                          <g transform={`translate(${TOPOLOGY_NODE_WIDTH / 2 - 38}, -28)`}>
                            <rect
                              x="-22"
                              y="-7"
                              width="44"
                              height="14"
                              rx="7"
                              className={
                                node.action === 'create'
                                  ? 'fill-emerald-100 dark:fill-emerald-950'
                                  : node.action === 'delete'
                                  ? 'fill-red-100 dark:fill-red-950'
                                  : 'fill-amber-100 dark:fill-amber-950'
                              }
                            />
                            <text
                              y="3"
                              textAnchor="middle"
                              fontSize="8.5"
                              fontWeight="700"
                              className={
                                node.action === 'create'
                                  ? 'fill-emerald-700 dark:fill-emerald-300'
                                  : node.action === 'delete'
                                  ? 'fill-red-700 dark:fill-red-300'
                                  : 'fill-amber-700 dark:fill-amber-300'
                              }
                            >
                              {actionBadge.label}
                            </text>
                          </g>
                        )}

                        {/* Connection handle ports on left & right boundaries */}
                        <circle cx={-TOPOLOGY_NODE_WIDTH / 2} cy="0" r="3.5" className="fill-stone-100 stroke-stone-400 dark:fill-stone-800 dark:stroke-stone-500" />
                        <circle cx={TOPOLOGY_NODE_WIDTH / 2} cy="0" r="3.5" className="fill-stone-100 stroke-stone-400 dark:fill-stone-800 dark:stroke-stone-500" />

                        {isMoved && <circle cx={TOPOLOGY_NODE_WIDTH / 2 - 12} cy={TOPOLOGY_NODE_HEIGHT / 2 - 12} r="3" className="fill-amber-500" />}
                      </g>
                    )
                  })}
                </g>
              </svg>
            </div>
          )}
        </div>

        {/* Detail Sidebar - Slides in on node selection */}
        {selected && (
          <aside className="space-y-4">
            <div className="card p-5">
              <div className="flex items-start justify-between">
                <div className="flex items-start gap-3">
                  <span
                    className="mt-1 h-3.5 w-3.5 shrink-0 rounded-full border-2"
                    style={{ borderColor: NODE_COLORS[selected.provider], backgroundColor: `${NODE_COLORS[selected.provider]}2e` }}
                  />
                  <div className="min-w-0">
                    <p className="label mb-0">{t('topology.selected')}</p>
                    <h3 className="break-words font-semibold text-stone-900 dark:text-stone-100">{selected.name}</h3>
                    <p className="mt-1 break-all font-mono text-[11px] leading-4 text-stone-500 dark:text-stone-400">{selected.id}</p>
                  </div>
                </div>
                <button
                  type="button"
                  className="rounded p-1 text-stone-400 hover:text-stone-700 dark:hover:text-stone-200"
                  onClick={() => setSelectedID(null)}
                  title="Close inspector"
                >
                  <CloseIcon className="h-4 w-4" />
                </button>
              </div>

              <dl className="mt-4 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
                <dt className="text-stone-500 dark:text-stone-400">{t('common.provider')}</dt>
                <dd className="text-right font-medium">{providerLabel(selected.provider)}</dd>
                <dt className="text-stone-500 dark:text-stone-400">{t('common.service')}</dt>
                <dd className="text-right font-medium">{selected.service}</dd>
                <dt className="text-stone-500 dark:text-stone-400">{t('common.type')}</dt>
                <dd className="text-right font-mono text-xs">{selected.type}</dd>
                {selected.module && (
                  <>
                    <dt className="text-stone-500 dark:text-stone-400">Module</dt>
                    <dd className="text-right font-mono text-xs">{selected.module}</dd>
                  </>
                )}
                {selected.region && (
                  <>
                    <dt className="text-stone-500 dark:text-stone-400">{t('common.region')}</dt>
                    <dd className="text-right font-medium">{selected.region}</dd>
                  </>
                )}
              </dl>

              {/* Attributes / Plan Values Preview */}
              {selected.values && Object.keys(selected.values).length > 0 && (
                <div className="mt-4">
                  <p className="label">Resource Attributes</p>
                  <pre className="scroll-slim max-h-36 overflow-auto rounded bg-stone-100 p-2 font-mono text-[11px] text-stone-800 dark:bg-stone-800 dark:text-stone-200">
                    {JSON.stringify(selected.values, null, 2)}
                  </pre>
                </div>
              )}

              {selectedEdges.length === 0 ? (
                <div className="mt-5 rounded-lg border border-dashed border-stone-300 px-3 py-3 text-sm text-stone-500 dark:border-stone-700 dark:text-stone-400">
                  {t('topology.noDependencies')}
                </div>
              ) : (
                <>
                  <ConnectionList
                    title={t('topology.outgoing')}
                    edges={outgoingEdges}
                    selectedID={selected.id}
                    nodeByID={nodeByID}
                    onSelect={setSelectedID}
                  />
                  <ConnectionList
                    title={t('topology.incoming')}
                    edges={incomingEdges}
                    selectedID={selected.id}
                    nodeByID={nodeByID}
                    onSelect={setSelectedID}
                    incoming
                  />
                </>
              )}
            </div>
          </aside>
        )}
      </div>

      {/* Relocated "How to Read the Graph" Modal / Popover */}
      {showGuideModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-stone-900/40 p-4 backdrop-blur-sm">
          <div className="w-full max-w-md rounded-xl bg-white p-6 shadow-xl dark:bg-stone-900">
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-stone-900 dark:text-stone-100">
                {t('topology.howToRead')}
              </h3>
              <button
                type="button"
                className="rounded p-1 text-stone-400 hover:text-stone-700 dark:hover:text-stone-200"
                onClick={() => setShowGuideModal(false)}
              >
                <CloseIcon className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-4">
              <div>
                <p className="label">Providers</p>
                <ul className="grid grid-cols-3 gap-2 text-xs">
                  {Object.entries(NODE_COLORS).map(([providerKey, color]) => (
                    <li key={providerKey} className="flex items-center gap-2">
                      <span className="h-3 w-3 rounded-full" style={{ backgroundColor: color }} />
                      <span>{providerLabel(providerKey)}</span>
                    </li>
                  ))}
                </ul>
              </div>

              <div>
                <p className="label">Architecture Containers</p>
                <div className="space-y-1.5 text-xs text-stone-600 dark:text-stone-300">
                  <p><strong className="text-indigo-600">VPC:</strong> Large outer boundary containing virtual network resources.</p>
                  <p><strong className="text-purple-600">Availability Zones:</strong> Regional zones enclosing zone-specific subnets.</p>
                  <p><strong className="text-emerald-600">Subnets:</strong> Boundary boxes enclosing instances and network interfaces.</p>
                </div>
              </div>

              <div className="space-y-2 border-t border-stone-200 pt-3 text-xs leading-5 text-stone-500 dark:border-stone-800 dark:text-stone-400">
                <p><span className="font-semibold text-stone-700 dark:text-stone-200">{t('topology.arrowLead')}</span> {t('topology.arrowBody')}</p>
                <p><span className="font-semibold text-stone-700 dark:text-stone-200">{t('topology.solidLead')}</span> {t('topology.solidBody')}</p>
                <p>{t('topology.dragHelp')}</p>
              </div>
            </div>

            <div className="mt-6 flex justify-end">
              <button
                type="button"
                className="btn-primary"
                onClick={() => setShowGuideModal(false)}
              >
                {t('common.close') || 'Close'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
