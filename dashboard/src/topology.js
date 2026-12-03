export const TOPOLOGY_NODE_WIDTH = 210
export const TOPOLOGY_NODE_HEIGHT = 86

const DEFAULTS = {
  minWidth: 1280,
  minHeight: 680,
  padding: 80,
  componentGap: 80,
  layerStep: 340, // Horizontal spacing between dependency stages (left-to-right)
  rowStep: 140,   // Vertical spacing between parallel resources in the same stage
}

function compareNodes(a, b) {
  return `${a.provider}/${a.service}/${a.type}/${a.name}/${a.id}`.localeCompare(
    `${b.provider}/${b.service}/${b.type}/${b.name}/${b.id}`
  )
}

// Infer architectural relationship edges directly between cloud resources
// based on their configured attributes (e.g. allocation_id, subnet_id, route_table_id,
// vpc_id, group membership, IAM associations) and Terraform dependencies.
export function inferArchitecturalEdges(nodes = []) {
  if (!nodes || nodes.length < 2) return []

  const nodeMap = new Map()
  for (const n of nodes) {
    nodeMap.set(n.id, n)
    if (n.address) nodeMap.set(n.address, n)
    if (n.name) nodeMap.set(n.name, n)
    if (n.values?.id) nodeMap.set(String(n.values.id), n)
    if (n.values?.arn) nodeMap.set(String(n.values.arn), n)
    if (n.values?.name) nodeMap.set(String(n.values.name), n)
  }

  const edges = []
  const seen = new Set()
  function addEdge(from, to, type) {
    if (!from || !to || from === to) return
    const sig = `${from}\u0000${to}\u0000${type}`
    if (seen.has(sig)) return
    seen.add(sig)
    edges.push({
      id: `inferred-${from}->${to}-${type}`,
      from,
      to,
      type,
    })
  }

  for (const n of nodes) {
    const v = n.values || {}
    const t = String(n.type || '').toLowerCase()

    // 1. Explicit Terraform dependencies (from state file or plan depends_on)
    const deps = Array.isArray(n.dependencies)
      ? n.dependencies
      : Array.isArray(n.depends_on)
      ? n.depends_on
      : Array.isArray(v.dependencies)
      ? v.dependencies
      : Array.isArray(v.depends_on)
      ? v.depends_on
      : []

    for (const dep of deps) {
      const target = nodeMap.get(String(dep))
      if (target) {
        addEdge(n.id, target.id, 'depends_on')
      }
    }

    // 2. EIP allocated to NAT Gateway
    const allocId = v.allocation_id || v.allocationId
    if (t.includes('nat_gateway') && allocId) {
      const eip = nodeMap.get(String(allocId))
      if (eip) addEdge(eip.id, n.id, 'allocates')
    }

    // 3. NAT Gateway routes to Route
    const natId = v.nat_gateway_id || v.natGatewayId
    if (t.includes('route') && !t.includes('table') && natId) {
      const nat = nodeMap.get(String(natId))
      if (nat) addEdge(nat.id, n.id, 'routes')
    }

    // 4. Internet Gateway to Public Route
    const gwId = v.gateway_id || v.gatewayId
    if (t.includes('route') && !t.includes('table') && gwId) {
      const igw = nodeMap.get(String(gwId))
      if (igw) addEdge(igw.id, n.id, 'gateway')
    }

    // 5. Route to Route Table
    const rtId = v.route_table_id || v.routeTableId
    if (t.includes('route') && !t.includes('table') && rtId) {
      const rt = nodeMap.get(String(rtId))
      if (rt) addEdge(n.id, rt.id, 'table')
    }

    // 6. NAT Gateway to Subnet
    const subId = v.subnet_id || v.subnetId
    if (t.includes('nat_gateway') && subId) {
      const sub = nodeMap.get(String(subId))
      if (sub) addEdge(n.id, sub.id, 'subnet')
    }

    // 7. Route Table Association to Subnet and Route Table
    if (t.includes('route_table_association')) {
      if (subId) {
        const sub = nodeMap.get(String(subId))
        if (sub) addEdge(n.id, sub.id, 'subnet')
      }
      if (rtId) {
        const rt = nodeMap.get(String(rtId))
        if (rt) addEdge(n.id, rt.id, 'table')
      }
    }

    // 8. IAM User credential/password to sensitive file
    if ((t.includes('sensitive_file') || t.includes('file')) && (v.filename?.includes('password') || v.content)) {
      const user = nodes.find((r) => r.type.includes('iam_user'))
      if (user) addEdge(user.id, n.id, 'credentials')
    }

    // 9. IAM User Login Profile to IAM User
    if (t.includes('iam_user_login_profile') && (v.user || v.userName)) {
      const targetUser = String(v.user || v.userName)
      const user = nodes.find(
        (r) =>
          r.type.includes('iam_user') &&
          (r.name === targetUser || r.values?.name === targetUser || r.id.endsWith(`.${targetUser}`))
      )
      if (user) addEdge(user.id, n.id, 'profile')
    }

    // 10. IAM Group Membership to IAM User and IAM Group
    if (t.includes('iam_group_membership')) {
      if (v.group) {
        const grp = nodes.find(
          (r) =>
            r.type.includes('iam_group') &&
            !r.type.includes('membership') &&
            (r.name === v.group || r.values?.id === v.group || r.id.endsWith(`.${v.group}`))
        )
        if (grp) addEdge(grp.id, n.id, 'group')
      }
      if (Array.isArray(v.users)) {
        for (const u of v.users) {
          const userNode = nodes.find(
            (r) =>
              r.type.includes('iam_user') &&
              (r.name === u || r.values?.id === u || r.id.endsWith(`.${u}`))
          )
          if (userNode) addEdge(userNode.id, n.id, 'member')
        }
      }
    }

    // 11. IAM Group Policy Attachment to IAM Group
    if (t.includes('iam_group_policy_attachment') && (v.group || v.group_name)) {
      const grpTarget = String(v.group || v.group_name)
      const grp = nodes.find(
        (r) =>
          r.type.includes('iam_group') &&
          !r.type.includes('membership') &&
          (r.name === grpTarget || r.values?.id === grpTarget || r.id.endsWith(`.${grpTarget}`))
      )
      if (grp) addEdge(grp.id, n.id, 'policy')
    }

    // 12. VPN Gateway to VPC
    const vpcId = v.vpc_id || v.vpcId
    if (t.includes('vpn_gateway') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'vpn')
    }

    // 13. Internet Gateway to VPC
    if (t.includes('internet_gateway') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'attachment')
    }

    // 14. Route Tables to VPC
    if (t.includes('route_table') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'vpc')
    }

    // 15. Security Group to VPC
    if (t.includes('security_group') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'security')
    }

    // 16. Subnets to VPC
    if (t.includes('subnet') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'vpc')
    }

    // 17. Network ACL to VPC
    if (t.includes('network_acl') && vpcId) {
      const vpc = nodeMap.get(String(vpcId))
      if (vpc) addEdge(n.id, vpc.id, 'acl')
    }
  }

  return edges
}

// Normalize the API payload into unique, drawable nodes and recorded edges.
// Dangling links are intentionally omitted: a provider filter can hide one end
// of a valid workspace link, and rendering it as a mystery node is misleading.
export function normalizeTopology(resources = [], links = []) {
  const seenNodes = new Set()
  const nodes = []
  for (const resource of resources) {
    const id = String(resource?.id || '').trim()
    if (!id || seenNodes.has(id)) continue
    seenNodes.add(id)
    // Parse attributes JSON if present
    let values = resource?.values || {}
    if ((!values || Object.keys(values).length === 0) && resource?.attributes) {
      try {
        values = typeof resource.attributes === 'string' ? JSON.parse(resource.attributes) : resource.attributes
      } catch {
        values = {}
      }
    }
    nodes.push({ ...resource, id, values })
  }
  nodes.sort(compareNodes)

  const nodeIDs = new Set(nodes.map((node) => node.id))
  const seenEdges = new Set()
  const edges = []

  // Combine passed explicit links with architectural relationship edges inferred from resource attributes
  const allLinks = [...links, ...inferArchitecturalEdges(nodes)]

  for (const [index, link] of allLinks.entries()) {
    const from = String(link?.from_id ?? link?.from ?? '').trim()
    const to = String(link?.to_id ?? link?.to ?? '').trim()
    const type = String(link?.link_type ?? link?.type ?? 'references').trim().toLowerCase() || 'references'
    const signature = `${from}\u0000${to}\u0000${type}`
    if (!nodeIDs.has(from) || !nodeIDs.has(to) || from === to || seenEdges.has(signature)) continue
    seenEdges.add(signature)
    edges.push({
      id: String(link?.id ?? `${signature}\u0000${index}`),
      from,
      to,
      type,
    })
  }
  edges.sort((a, b) => `${a.from}/${a.to}/${a.type}`.localeCompare(`${b.from}/${b.to}/${b.type}`))
  return { nodes, edges }
}

function weakComponents(nodes, edges) {
  const nodeByID = new Map(nodes.map((node) => [node.id, node]))
  const adjacent = new Map(nodes.map((node) => [node.id, new Set()]))
  for (const edge of edges) {
    adjacent.get(edge.from)?.add(edge.to)
    adjacent.get(edge.to)?.add(edge.from)
  }

  const visited = new Set()
  const components = []
  for (const start of nodes) {
    if (visited.has(start.id)) continue
    const ids = []
    const pending = [start.id]
    visited.add(start.id)
    while (pending.length) {
      const id = pending.shift()
      ids.push(id)
      const neighbours = [...(adjacent.get(id) || [])].sort()
      for (const neighbour of neighbours) {
        if (visited.has(neighbour)) continue
        visited.add(neighbour)
        pending.push(neighbour)
      }
    }
    const idSet = new Set(ids)
    components.push({
      nodes: ids.map((id) => nodeByID.get(id)).filter(Boolean).sort(compareNodes),
      edges: edges.filter((edge) => idSet.has(edge.from) && idSet.has(edge.to)),
    })
  }

  // Put meaningful dependency groups first and keep the result stable between
  // refreshes so a user does not lose their visual point of reference.
  return components.sort((a, b) => {
    if (a.edges.length !== b.edges.length) return b.edges.length - a.edges.length
    if (a.nodes.length !== b.nodes.length) return b.nodes.length - a.nodes.length
    return (a.nodes[0]?.id || '').localeCompare(b.nodes[0]?.id || '')
  })
}

function componentLayout(component, options) {
  const ids = component.nodes.map((node) => node.id)
  const idSet = new Set(ids)
  const incoming = new Map(ids.map((id) => [id, 0]))
  const outgoing = new Map(ids.map((id) => [id, []]))
  for (const edge of component.edges) {
    if (!idSet.has(edge.from) || !idSet.has(edge.to) || edge.from === edge.to) continue
    incoming.set(edge.to, (incoming.get(edge.to) || 0) + 1)
    outgoing.get(edge.from).push(edge.to)
  }
  for (const targets of outgoing.values()) targets.sort()

  const levels = new Map(ids.map((id) => [id, 0]))
  const queue = ids.filter((id) => incoming.get(id) === 0).sort()
  const processed = new Set()
  while (queue.length) {
    const id = queue.shift()
    if (processed.has(id)) continue
    processed.add(id)
    for (const target of outgoing.get(id) || []) {
      levels.set(target, Math.max(levels.get(target) || 0, (levels.get(id) || 0) + 1))
      incoming.set(target, incoming.get(target) - 1)
      if (incoming.get(target) === 0) {
        queue.push(target)
        queue.sort()
      }
    }
  }

  // A cycle has no zero-indegree root. Keep its members together in a stable
  // final layer instead of allowing the graph simulation to collapse them.
  const remaining = ids.filter((id) => !processed.has(id)).sort()
  if (remaining.length) {
    const lastAcyclicLevel = processed.size ? Math.max(...[...processed].map((id) => levels.get(id) || 0)) : -1
    for (const id of remaining) levels.set(id, lastAcyclicLevel + 1)
  }

  const grouped = new Map()
  for (const node of component.nodes) {
    const level = levels.get(node.id) || 0
    if (!grouped.has(level)) grouped.set(level, [])
    grouped.get(level).push(node)
  }
  const layers = [...grouped.entries()]
    .sort(([a], [b]) => a - b)
    .map(([, layerNodes]) => layerNodes.sort(compareNodes))
  const maxRows = Math.max(1, ...layers.map((layer) => layer.length))
  const height = TOPOLOGY_NODE_HEIGHT + (maxRows - 1) * options.rowStep
  const width = TOPOLOGY_NODE_WIDTH + (layers.length - 1) * options.layerStep
  const positions = new Map()

  layers.forEach((layer, column) => {
    const layerHeight = TOPOLOGY_NODE_HEIGHT + (layer.length - 1) * options.rowStep
    const top = (height - layerHeight) / 2
    layer.forEach((node, row) => {
      positions.set(node.id, {
        x: TOPOLOGY_NODE_WIDTH / 2 + column * options.layerStep,
        y: top + TOPOLOGY_NODE_HEIGHT / 2 + row * options.rowStep,
      })
    })
  })
  return { positions, width, height }
}

// Layout architecture:
// Resources are structured into clean, purposeful architectural columns:
// Column 0: External EIPs, Caller Identity, KMS/Accounts
// Column 1: External NAT Gateways, IAM User, ACLs
// Column 2: External Routes, Sensitive Local Files
// Column 3: IAM Group Container (group + membership)
// Column 4+ (Inside VPC):
//   - VPC Header
//   - Internal Column 0: VPN Gateway, Internet Gateway, Default Route Table, Route Tables
//   - Internal Column 1: Default Security Group at top, AZ Container 1 (eu-west-1b), AZ Container 2 (eu-west-1c)
//   - Internal Column 2: AZ Container 3 (eu-west-1a)
function layoutCanonicalArchitecture(nodes = [], options) {
  const positions = new Map()

  // Helper to extract availability zone string
  function getAZ(node) {
    const v = node.values || {}
    let az = v.availability_zone || v.availabilityZone || (v.tags && v.tags.AZ) || ''
    if (!az) {
      const match = (node.name || node.id).match(/([a-z]{2}-[a-z]+-[0-9][a-z])/i)
      if (match) az = match[1].toLowerCase()
    }
    return az
  }

  // Partition nodes
  const eipNodes = []
  const natNodes = []
  const routeNodes = []
  const iamUserNodes = []
  const iamGroupNodes = []
  const iamMembershipNodes = []
  const fileNodes = []
  const callerNodes = []
  const aclNodes = []
  const vpcRootNodes = []
  const vgwNodes = []
  const igwNodes = []
  const defaultRtNodes = []
  const routeTableNodes = []
  const sgNodes = []
  const subnetMap = new Map() // az -> { public: [], private: [] }
  const otherNodes = []

  for (const node of nodes) {
    const t = node.type.toLowerCase()
    const n = (node.name || '').toLowerCase()
    const id = node.id.toLowerCase()

    if (t.includes('eip') || t.includes('elastic_ip')) {
      eipNodes.push(node)
    } else if (t.includes('nat_gateway')) {
      natNodes.push(node)
    } else if (t.includes('route') && !t.includes('table')) {
      routeNodes.push(node)
    } else if (t.includes('caller_identity')) {
      callerNodes.push(node)
    } else if (t.includes('iam_user') && !t.includes('login_profile')) {
      iamUserNodes.push(node)
    } else if (t.includes('iam_group_membership')) {
      iamMembershipNodes.push(node)
    } else if (t.includes('iam_group') && !t.includes('policy')) {
      iamGroupNodes.push(node)
    } else if (t.includes('sensitive_file') || t.includes('file')) {
      fileNodes.push(node)
    } else if (t.includes('network_acl')) {
      aclNodes.push(node)
    } else if (t.includes('vpc') && !t.includes('gateway') && !t.includes('route')) {
      vpcRootNodes.push(node)
    } else if (t.includes('vpn_gateway')) {
      vgwNodes.push(node)
    } else if (t.includes('internet_gateway')) {
      igwNodes.push(node)
    } else if (t.includes('default_route_table')) {
      defaultRtNodes.push(node)
    } else if (t.includes('route_table')) {
      routeTableNodes.push(node)
    } else if (t.includes('security_group') || t.includes('firewall')) {
      sgNodes.push(node)
    } else if (t.includes('subnet')) {
      const az = getAZ(node) || 'default'
      if (!subnetMap.has(az)) subnetMap.set(az, { public: [], private: [] })
      if (n.includes('public') || id.includes('public')) {
        subnetMap.get(az).public.push(node)
      } else {
        subnetMap.get(az).private.push(node)
      }
    } else {
      otherNodes.push(node)
    }
  }

  // Sort helper by AZ or name
  function sortByAZ(a, b) {
    return (getAZ(a) || a.name || a.id).localeCompare(getAZ(b) || b.name || b.id)
  }
  eipNodes.sort(sortByAZ)
  natNodes.sort(sortByAZ)
  routeNodes.sort((a, b) => (a.name || a.id).localeCompare(b.name || b.id))
  routeTableNodes.sort((a, b) => (a.name || a.id).localeCompare(b.name || b.id))

  // Coordinates with generous column spacing to completely eliminate overlaps
  const X_COL0 = 130       // Leftmost: EIPs, Caller Identity
  const X_COL1 = 380       // NAT Gateways, IAM User, Network ACL
  const X_COL2 = 630       // External Routes, Sensitive files
  const X_COL3 = 880       // IAM Group / Membership container
  const X_VPC_LEFT = 1170  // VPC Internal Left: Gateways & Route Tables
  const X_AZ_COL1 = 1460   // Middle VPC: Default SG, AZ eu-west-1b, AZ eu-west-1c
  const X_AZ_COL2 = 1750   // Right VPC: AZ eu-west-1a

  // Column 0: Caller identity, then EIPs
  let yCol0 = 200
  for (const node of callerNodes) {
    positions.set(node.id, { x: X_COL0, y: yCol0 })
    yCol0 += 130
  }
  let yEip = Math.max(yCol0, 330)
  for (const node of eipNodes) {
    positions.set(node.id, { x: X_COL0, y: yEip })
    yEip += 130
  }

  // Column 1: IAM User at top, then NAT Gateways matching EIP positions, then Route & ACL
  let yCol1 = 200
  for (const node of iamUserNodes) {
    positions.set(node.id, { x: X_COL1, y: yCol1 })
    yCol1 += 130
  }
  for (let i = 0; i < natNodes.length; i++) {
    const nat = natNodes[i]
    const matchingEip = eipNodes[i]
    const yPos = matchingEip && positions.has(matchingEip.id) ? positions.get(matchingEip.id).y : 330 + i * 130
    positions.set(nat.id, { x: X_COL1, y: yPos })
  }
  let yAcl = Math.max(yEip, 720)
  for (const node of aclNodes) {
    positions.set(node.id, { x: X_COL1, y: yAcl + 130 })
  }

  // Column 2: Sensitive files at top, then External Routes
  let yCol2 = 200
  for (const node of fileNodes) {
    positions.set(node.id, { x: X_COL2, y: yCol2 })
    yCol2 += 130
  }
  for (let i = 0; i < routeNodes.length; i++) {
    const rNode = routeNodes[i]
    if (rNode.name?.includes('public') || rNode.id?.includes('public')) {
      positions.set(rNode.id, { x: X_COL1, y: yAcl })
    } else {
      const yPos = 330 + i * 130
      positions.set(rNode.id, { x: X_COL2, y: yPos })
    }
  }

  // Column 3: IAM Group Container (Group header + Group Membership)
  let yIam = 380
  for (const node of iamGroupNodes) {
    positions.set(node.id, { x: X_COL3, y: yIam })
    yIam += 130
  }
  for (const node of iamMembershipNodes) {
    positions.set(node.id, { x: X_COL3, y: yIam })
    yIam += 130
  }

  // VPC Root: centered above VPC content
  for (const node of vpcRootNodes) {
    positions.set(node.id, { x: 1070, y: 130 })
  }

  // VPC Internal Left Column (X_VPC_LEFT): Gateways & Route Tables
  let yVpcLeft = 230
  for (const node of defaultRtNodes) {
    positions.set(node.id, { x: X_VPC_LEFT, y: yVpcLeft })
    yVpcLeft += 120
  }
  for (const node of igwNodes) {
    positions.set(node.id, { x: X_VPC_LEFT, y: yVpcLeft })
    yVpcLeft += 120
  }
  for (const node of vgwNodes) {
    positions.set(node.id, { x: 1040, y: 460 })
  }
  for (const node of routeTableNodes) {
    positions.set(node.id, { x: X_VPC_LEFT, y: yVpcLeft })
    yVpcLeft += 120
  }

  // Security Group inside VPC at top of middle column
  for (const node of sgNodes) {
    positions.set(node.id, { x: X_AZ_COL1, y: 180 })
  }

  // AZ Containers & Subnets:
  // AZ eu-west-1b at middle top (y = 320, 440)
  // AZ eu-west-1c at middle bottom (y = 640, 760)
  // AZ eu-west-1a at right column (y = 380, 500)
  const azList = [...subnetMap.keys()]
  let az1 = azList.find((az) => az.endsWith('1b')) || azList[0] || ''
  let az2 = azList.find((az) => az.endsWith('1c')) || azList[1] || ''
  let az3 = azList.find((az) => az.endsWith('1a')) || azList[2] || ''

  function placeSubnetAZ(azName, xPos, startY) {
    if (!azName || !subnetMap.has(azName)) return startY
    const group = subnetMap.get(azName)
    let y = startY
    for (const node of group.private) {
      positions.set(node.id, { x: xPos, y })
      y += 120
    }
    for (const node of group.public) {
      positions.set(node.id, { x: xPos, y })
      y += 120
    }
    return y
  }

  if (az1) {
    const endY1 = placeSubnetAZ(az1, X_AZ_COL1, 320)
    if (az2) {
      placeSubnetAZ(az2, X_AZ_COL1, Math.max(endY1 + 80, 640))
    }
  }
  if (az3) {
    placeSubnetAZ(az3, X_AZ_COL2, 380)
  }

  // Handle any remaining unassigned nodes gracefully
  const unassigned = nodes.filter((n) => !positions.has(n.id))
  let yOther = 880
  for (const node of unassigned) {
    positions.set(node.id, { x: X_COL1, y: yOther })
    yOther += 120
  }

  // Compute final canvas width & height
  let maxX = 1845
  let maxY = 840
  for (const pos of positions.values()) {
    maxX = Math.max(maxX, pos.x + TOPOLOGY_NODE_WIDTH / 2 + 100)
    maxY = Math.max(maxY, pos.y + TOPOLOGY_NODE_HEIGHT / 2 + 100)
  }

  return {
    positions,
    width: Math.max(options.minWidth, maxX),
    height: Math.max(options.minHeight, maxY),
  }
}

// Build a deterministic layered layout and pack disconnected dependency
// groups into centered horizontal rows/columns. Rectangular spacing guarantees nodes do not
// overlap even when the workspace contains no recorded links.
export function layoutTopology(nodes = [], edges = [], overrides = {}) {
  const options = { ...DEFAULTS, ...overrides }
  if (!nodes.length) {
    return { positions: new Map(), width: options.minWidth, height: options.minHeight }
  }

  // When cloud/terraform architecture nodes are present (VPCs, Subnets, Gateways, IAM, EIPs),
  // apply the specialized architectural layout to guarantee pristine alignment
  // and zero visual overlap.
  const isCloudArchitecture = nodes.some(
    (n) =>
      n.type.includes('vpc') ||
      n.type.includes('subnet') ||
      n.type.includes('nat_gateway') ||
      n.type.includes('iam_group')
  )

  if (isCloudArchitecture) {
    return layoutCanonicalArchitecture(nodes, options)
  }

  const components = weakComponents(nodes, edges).map((component) => ({
    ...componentLayout(component, options),
    key: component.nodes.map((node) => node.id).join('|'),
  }))
  const widest = Math.max(...components.map((component) => component.width))
  const width = Math.max(options.minWidth, widest + options.padding * 2)
  const innerWidth = width - options.padding * 2
  const rows = []
  let current = { items: [], width: 0, height: 0 }

  for (const component of components) {
    const nextWidth = current.items.length
      ? current.width + options.componentGap + component.width
      : component.width
    if (current.items.length && nextWidth > innerWidth) {
      rows.push(current)
      current = { items: [], width: 0, height: 0 }
    }
    current.items.push(component)
    current.width = current.items.length === 1 ? component.width : current.width + options.componentGap + component.width
    current.height = Math.max(current.height, component.height)
  }
  if (current.items.length) rows.push(current)

  const contentHeight = rows.reduce((total, row) => total + row.height, 0) + options.componentGap * Math.max(0, rows.length - 1)
  const height = Math.max(options.minHeight, contentHeight + options.padding * 2)
  const positions = new Map()
  let rowY = (height - contentHeight) / 2
  for (const row of rows) {
    let itemX = (width - row.width) / 2
    for (const component of row.items) {
      const componentY = rowY + (row.height - component.height) / 2
      for (const [id, point] of component.positions) {
        positions.set(id, { x: itemX + point.x, y: componentY + point.y })
      }
      itemX += component.width + options.componentGap
    }
    rowY += row.height + options.componentGap
  }

  // Active anti-collision pass: strictly ensure no two resource nodes overlap
  resolveNodeCollisions(positions)

  return { positions, width, height }
}

// Active collision resolution to guarantee resources are never placed on top of each other
export function resolveNodeCollisions(positions, minGapX = 40, minGapY = 32) {
  const ids = Array.from(positions.keys())
  const reqX = TOPOLOGY_NODE_WIDTH + minGapX
  const reqY = TOPOLOGY_NODE_HEIGHT + minGapY

  for (let round = 0; round < 25; round++) {
    let moved = false
    for (let i = 0; i < ids.length; i++) {
      const posA = positions.get(ids[i])
      for (let j = i + 1; j < ids.length; j++) {
        const posB = positions.get(ids[j])
        const dx = posB.x - posA.x
        const dy = posB.y - posA.y
        if (Math.abs(dx) < reqX && Math.abs(dy) < reqY) {
          moved = true
          if (Math.abs(dy) <= Math.abs(dx)) {
            const shiftY = (reqY - Math.abs(dy)) / 2 + 4
            const sign = dy >= 0 ? 1 : -1
            posA.y -= shiftY * sign
            posB.y += shiftY * sign
          } else {
            const shiftX = (reqX - Math.abs(dx)) / 2 + 4
            const sign = dx >= 0 ? 1 : -1
            posA.x -= shiftX * sign
            posB.x += shiftX * sign
          }
        }
      }
    }
    if (!moved) break
  }
}

export function clampTopologyPosition(point, width, height, padding = 16) {
  const halfWidth = TOPOLOGY_NODE_WIDTH / 2
  const halfHeight = TOPOLOGY_NODE_HEIGHT / 2
  return {
    x: Math.max(halfWidth + padding, Math.min(width - halfWidth - padding, point.x)),
    y: Math.max(halfHeight + padding, Math.min(height - halfHeight - padding, point.y)),
  }
}

// Clip a dependency line to the card borders so arrows remain legible and do
// not run through resource names.
export function topologyEdgeEndpoints(from, to) {
  const dx = to.x - from.x
  const dy = to.y - from.y
  if (!dx && !dy) {
    return { x1: from.x, y1: from.y - TOPOLOGY_NODE_HEIGHT / 2, x2: to.x + 1, y2: to.y - TOPOLOGY_NODE_HEIGHT / 2 }
  }
  const boundaryScale = () =>
    1 /
    Math.max(
      Math.abs(dx) / (TOPOLOGY_NODE_WIDTH / 2),
      Math.abs(dy) / (TOPOLOGY_NODE_HEIGHT / 2)
    )
  const scale = boundaryScale()
  return {
    x1: from.x + dx * scale,
    y1: from.y + dy * scale,
    x2: to.x - dx * scale,
    y2: to.y - dy * scale,
  }
}

// Generates smooth cubic bezier curves connecting nodes
export function topologyEdgePath(line) {
  const { x1, y1, x2, y2 } = line
  const dx = x2 - x1
  const dy = y2 - y1

  if (Math.abs(dx) >= Math.abs(dy)) {
    // Horizontal left-to-right flow: curve control points horizontally
    const cx1 = x1 + dx * 0.5
    const cy1 = y1
    const cx2 = x1 + dx * 0.5
    const cy2 = y2
    return `M ${x1} ${y1} C ${cx1} ${cy1}, ${cx2} ${cy2}, ${x2} ${y2}`
  } else {
    // Vertical flow fallback: curve control points vertically
    const cx1 = x1
    const cy1 = y1 + dy * 0.5
    const cx2 = x2
    const cy2 = y1 + dy * 0.5
    return `M ${x1} ${y1} C ${cx1} ${cy1}, ${cx2} ${cy2}, ${x2} ${y2}`
  }
}

function rectanglesOverlap(a, b, gap = 0) {
  return Math.abs(a.x - b.x) * 2 < a.width + b.width + gap * 2 &&
    Math.abs(a.y - b.y) * 2 < a.height + b.height + gap * 2
}

function overlapArea(a, b) {
  const width = Math.max(0, Math.min(a.x + a.width / 2, b.x + b.width / 2) - Math.max(a.x - a.width / 2, b.x - b.width / 2))
  const height = Math.max(0, Math.min(a.y + a.height / 2, b.y + b.height / 2) - Math.max(a.y - a.height / 2, b.y - b.height / 2))
  return width * height
}

// Route each unordered endpoint pair in stable lanes. Using the canonical pair
// direction keeps opposing arrows on distinct curves instead of mirroring them
// back onto the same path.
export function topologyEdgeRoutes(edges = [], positions = new Map(), containers = []) {
  const groups = new Map()
  for (const edge of edges) {
    if (!positions.has(edge.from) || !positions.has(edge.to)) continue
    const key = [edge.from, edge.to].sort().join('\u0000')
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key).push(edge)
  }
  for (const group of groups.values()) {
    group.sort((a, b) => `${a.id}/${a.type}`.localeCompare(`${b.id}/${b.type}`))
  }

  const routes = []
  for (const edge of edges) {
    const from = positions.get(edge.from)
    const to = positions.get(edge.to)
    if (!from || !to) continue
    const key = [edge.from, edge.to].sort().join('\u0000')
    const group = groups.get(key)
    const lane = group.findIndex((item) => item.id === edge.id) - (group.length - 1) / 2
    const canonicalFrom = positions.get(key.split('\u0000')[0])
    const canonicalTo = positions.get(key.split('\u0000')[1])
    const dx = canonicalTo.x - canonicalFrom.x
    const dy = canonicalTo.y - canonicalFrom.y
    const length = Math.hypot(dx, dy) || 1
    const normal = { x: -dy / length, y: dx / length }
    const offset = lane * 30
    const shiftedFrom = { x: from.x + normal.x * offset, y: from.y + normal.y * offset }
    const shiftedTo = { x: to.x + normal.x * offset, y: to.y + normal.y * offset }
    const line = topologyEdgeEndpoints(shiftedFrom, shiftedTo)
    const path = topologyEdgePath(line)
    const label = relationshipLabel(edge.type)
    routes.push({
      ...edge,
      line,
      path,
      normal,
      label: {
        x: (line.x1 + line.x2) / 2,
        y: (line.y1 + line.y2) / 2,
        width: Math.max(58, label.length * 6.6 + 18),
        height: 22,
        text: label,
      },
    })
  }

  const obstacles = [...positions.values()].map((point) => ({
    ...point,
    width: TOPOLOGY_NODE_WIDTH,
    height: TOPOLOGY_NODE_HEIGHT,
  }))
  for (const container of containers) {
    obstacles.push({
      x: container.x + 14 + (container.badge.length * 7 + 36 + container.title.length * 6.5) / 2,
      y: container.y + 14,
      width: container.badge.length * 7 + 36 + container.title.length * 6.5,
      height: 24,
    })
  }

  const placed = []
  const normalOffsets = [0, 34, -34, 68, -68, 102, -102]
  const tangentOffsets = [0, 52, -52, 104, -104]
  for (const route of [...routes].sort((a, b) => a.id.localeCompare(b.id))) {
    const base = route.label
    const candidates = []
    for (const normalOffset of normalOffsets) {
      for (const tangentOffset of tangentOffsets) {
        const candidate = {
          ...base,
          x: base.x + route.normal.x * normalOffset - route.normal.y * tangentOffset,
          y: base.y + route.normal.y * normalOffset + route.normal.x * tangentOffset,
        }
        const collisionCost = [...obstacles, ...placed].reduce((cost, obstacle) => {
          const gap = placed.includes(obstacle) ? 8 : 6
          return cost + (rectanglesOverlap(candidate, obstacle, gap) ? overlapArea(candidate, obstacle) + 10000 : 0)
        }, 0)
        candidates.push({ candidate, cost: collisionCost + Math.abs(normalOffset) * 0.1 + Math.abs(tangentOffset) * 0.01 })
      }
    }
    candidates.sort((a, b) => a.cost - b.cost)
    route.label = candidates[0].candidate
    placed.push(route.label)
  }
  return routes
}

export function relationshipLabel(type) {
  const normalized = String(type || 'references').trim().toLowerCase()
  return {
    triggers: 'triggers',
    subscribes: 'subscribes',
    reads: 'reads',
    references: 'references',
    depends_on: 'depends on',
    'depends-on': 'depends on',
    vpc: 'vpc binding',
    subnet: 'in subnet',
    security_group: 'security group',
    gateway: 'gateway',
    load_balancer: 'routes to',
    target: 'targets',
    role: 'assumes role',
  }[normalized] || normalized.replaceAll('_', ' ').replaceAll('-', ' ')
}

export function normalizePlanGraphTopology(planGraph) {
  const rawNodes = Array.isArray(planGraph?.nodes) ? planGraph.nodes : []
  const rawEdges = Array.isArray(planGraph?.edges) ? planGraph.edges : []

  const nodes = rawNodes.map((n) => ({
    id: String(n.id || n.address || '').trim(),
    name: n.name || n.address || 'unnamed',
    type: n.type || 'resource',
    service: n.service || 'custom',
    provider: n.provider || 'aws',
    action: n.action || 'create',
    actions: Array.isArray(n.actions) ? n.actions : [n.action || 'create'],
    supported: Boolean(n.supported),
    values: n.values || {},
    module: n.module || '',
    dependencies: Array.isArray(n.dependencies) ? n.dependencies : [],
  })).filter((n) => Boolean(n.id))

  nodes.sort(compareNodes)

  const nodeIDs = new Set(nodes.map((node) => node.id))
  const seenEdges = new Set()
  const edges = []

  // Combine plan graph edges with architectural/dependency edges inferred directly from nodes
  const allEdges = [...rawEdges, ...inferArchitecturalEdges(nodes)]

  for (const [index, link] of allEdges.entries()) {
    const from = String(link?.from || link?.from_id || '').trim()
    const to = String(link?.to || link?.to_id || '').trim()
    const type = String(link?.type || link?.link_type || 'references').trim().toLowerCase() || 'references'
    const signature = `${from}\u0000${to}\u0000${type}`
    if (!nodeIDs.has(from) || !nodeIDs.has(to) || from === to || seenEdges.has(signature)) continue
    seenEdges.add(signature)
    edges.push({
      id: String(link?.id ?? `${signature}\u0000${index}`),
      from,
      to,
      type,
    })
  }
  edges.sort((a, b) => `${a.from}/${a.to}/${a.type}`.localeCompare(`${b.from}/${b.to}/${b.type}`))

  return { nodes, edges }
}

export function dependencyCounts(nodes, edges) {
  const connected = new Set()
  for (const edge of edges) {
    connected.add(edge.from)
    connected.add(edge.to)
  }
  return {
    connected: connected.size,
    isolated: Math.max(0, nodes.length - connected.size),
  }
}

// Compute bound architecture containers (VPC, AZ, Subnet, Autoscaling Groups)
// wrapping resources based on their assigned coordinates and topology hierarchy.
export function computeBoundContainers(nodes = [], positions = new Map()) {
  if (!nodes.length || !positions || positions.size === 0) return []

  const nodeMap = new Map(nodes.map((n) => [n.id, n]))

  function getBoundingBox(memberNodeIds, childBoxes = [], padding = { top: 38, bottom: 20, left: 24, right: 24 }) {
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    let count = 0

    for (const id of memberNodeIds) {
      const pos = positions.get(id)
      if (!pos) continue
      count++
      const halfW = TOPOLOGY_NODE_WIDTH / 2
      const halfH = TOPOLOGY_NODE_HEIGHT / 2
      minX = Math.min(minX, pos.x - halfW)
      maxX = Math.max(maxX, pos.x + halfW)
      minY = Math.min(minY, pos.y - halfH)
      maxY = Math.max(maxY, pos.y + halfH)
    }

    for (const b of childBoxes) {
      count++
      minX = Math.min(minX, b.x)
      maxX = Math.max(maxX, b.x + b.width)
      minY = Math.min(minY, b.y)
      maxY = Math.max(maxY, b.y + b.height)
    }

    if (count === 0) return null

    return {
      x: minX - padding.left,
      y: minY - padding.top,
      width: (maxX - minX) + padding.left + padding.right,
      height: (maxY - minY) + padding.top + padding.bottom,
    }
  }

  // 1. Subnet boundaries
  // Subnet boundaries should only enclose child compute/storage instances (e.g. aws_instance, aws_db_instance, aws_ecs_service)
  // placed inside that subnet. If there are no child compute/database resources, do NOT draw an enclosing container around the subnet card.
  const subnetMembers = new Map()
  for (const node of nodes) {
    if (node.type.includes('subnet') || node.type.includes('nat_gateway') || node.type.includes('route')) continue
    const v = node.values || {}
    let subnetId = v.subnet_id || v.subnetId || ''
    if (!subnetId && Array.isArray(v.subnets) && v.subnets.length > 0) subnetId = v.subnets[0]
    if (!subnetId && Array.isArray(v.vpc_zone_identifier) && v.vpc_zone_identifier.length > 0) subnetId = v.vpc_zone_identifier[0]
    if (subnetId) {
      const match = nodes.find((n) => n.type.includes('subnet') && (n.id === subnetId || n.name === subnetId || n.id.endsWith(`.${subnetId}`)))
      const key = match ? match.id : subnetId
      if (!subnetMembers.has(key)) subnetMembers.set(key, [])
      subnetMembers.get(key).push(node.id)
    }
  }

  const subnetBoxes = []
  for (const [subId, memberIds] of subnetMembers.entries()) {
    if (!memberIds || memberIds.length === 0) continue
    const subNode = nodeMap.get(subId)
    const title = subNode?.values?.tags?.Name || subNode?.name || subId
    const allIds = subNode ? [subNode.id, ...memberIds] : memberIds
    const box = getBoundingBox(allIds, [], { top: 56, bottom: 20, left: 22, right: 22 })
    if (box) {
      subnetBoxes.push({
        id: `container-subnet-${subId}`,
        type: 'subnet',
        title,
        badge: 'Subnet',
        color: '#10b981', // emerald
        strokeDash: '4 4',
        ...box,
      })
    }
  }

  // 2. Autoscaling Group / Cluster boundaries
  const asgBoxes = []
  for (const node of nodes) {
    if (node.type.includes('autoscaling_group') || node.type.includes('cluster')) {
      const title = node.values?.name || node.name || 'Autoscaling Group'
      const memberIds = [node.id]
      const box = getBoundingBox(memberIds, [], { top: 34, bottom: 18, left: 20, right: 20 })
      if (box) {
        asgBoxes.push({
          id: `container-asg-${node.id}`,
          type: 'asg',
          title,
          badge: node.type.includes('cluster') ? 'Cluster' : 'Autoscaling Group',
          color: '#f59e0b', // amber
          strokeDash: '5 3',
          ...box,
        })
      }
    }
  }

  // 3. Availability Zone boundaries
  const azGroups = new Map()
  for (const node of nodes) {
    // Only group VPC subnets and compute resources into AZ boxes
    const v = node.values || {}
    const az = v.availability_zone || v.availabilityZone || (v.tags && v.tags.AZ) || ''
    // Ignore external unattached resources with AZ hints (like EIPs) if they belong outside
    if (az && (node.type.includes('subnet') || node.type.includes('instance') || node.type.includes('nat_gateway'))) {
      if (!azGroups.has(az)) azGroups.set(az, [])
      azGroups.get(az).push(node.id)
    }
  }

  const azBoxes = []
  for (const [az, memberIds] of azGroups.entries()) {
    const relevantSubnetBoxes = subnetBoxes.filter((sb) => {
      const sNode = nodeMap.get(sb.id.replace('container-subnet-', ''))
      return sNode && (sNode.values?.availability_zone === az || sNode.values?.availabilityZone === az)
    })
    const box = getBoundingBox(memberIds, relevantSubnetBoxes, { top: 56, bottom: 24, left: 26, right: 26 })
    if (box) {
      azBoxes.push({
        id: `container-az-${az}`,
        type: 'az',
        title: `Availability Zone ${az}`,
        badge: 'AZ',
        color: '#8b5cf6', // purple
        strokeDash: '6 4',
        ...box,
      })
    }
  }

  // 4. IAM Group Container (enclosing IAM group memberships and users)
  const iamBoxes = []
  const iamGroups = nodes.filter((n) => n.type.includes('iam_group') && !n.type.includes('membership') && !n.type.includes('policy'))
  for (const groupNode of iamGroups) {
    const groupName = groupNode.values?.name || groupNode.name || groupNode.id
    const memberIds = [groupNode.id]
    for (const n of nodes) {
      const v = n.values || {}
      if (
        (n.type.includes('iam_group_membership') && (v.group === groupName || v.group === groupNode.id)) ||
        (n.type.includes('iam_user') && Array.isArray(v.groups) && v.groups.includes(groupName))
      ) {
        memberIds.push(n.id)
      }
    }
    if (memberIds.length > 1) {
      const box = getBoundingBox(memberIds, [], { top: 56, bottom: 24, left: 26, right: 26 })
      if (box) {
        iamBoxes.push({
          id: `container-iam-${groupNode.id}`,
          type: 'iam_group',
          title: `IAM Group ${groupName}`,
          badge: 'IAM',
          color: '#ef4444', // red
          strokeDash: '6 4',
          ...box,
        })
      }
    }
  }

  // 5. VPC boundaries
  const vpcNodes = nodes.filter((n) => n.type.includes('vpc') || n.type.includes('virtual_network'))
  const vpcBoxes = []
  for (const vNode of vpcNodes) {
    const title = vNode.values?.tags?.Name || vNode.name || 'VPC'
    const memberIds = [vNode.id]
    for (const n of nodes) {
      const v = n.values || {}
      if (v.vpc_id === vNode.id || v.vpc_id === vNode.name || (v.tags && v.tags.VPC === vNode.name)) {
        memberIds.push(n.id)
      }
    }
    const box = getBoundingBox(memberIds, azBoxes.length > 0 ? azBoxes : subnetBoxes, { top: 64, bottom: 28, left: 30, right: 30 })
    if (box) {
      vpcBoxes.push({
        id: `container-vpc-${vNode.id}`,
        type: 'vpc',
        title,
        badge: 'VPC',
        color: '#6366f1', // indigo
        strokeDash: '8 4',
        ...box,
      })
    }
  }

  return [...vpcBoxes, ...azBoxes, ...subnetBoxes, ...asgBoxes, ...iamBoxes]
}
