import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import {
  clampTopologyPosition,
  computeBoundContainers,
  inferArchitecturalEdges,
  layoutTopology,
  normalizePlanGraphTopology,
  normalizeTopology,
  relationshipLabel,
  TOPOLOGY_NODE_HEIGHT,
  TOPOLOGY_NODE_WIDTH,
  topologyEdgeEndpoints,
  topologyEdgePath,
  topologyEdgeRoutes,
} from '../src/topology.js'

const topologyPage = new URL('../src/pages/dashboard/Topology.jsx', import.meta.url)

test('unconnected resources receive stable non-overlapping positions', () => {
  const resources = [
    { id: 'aws/s3/bucket/alpha', provider: 'aws', service: 's3', type: 'bucket', name: 'alpha' },
    { id: 'aws/sqs/queue/beta', provider: 'aws', service: 'sqs', type: 'queue', name: 'beta' },
    { id: 'gcp/storage/bucket/gamma', provider: 'gcp', service: 'storage', type: 'bucket', name: 'gamma' },
  ]
  const { nodes, edges } = normalizeTopology(resources, [])
  const layout = layoutTopology(nodes, edges)

  assert.equal(layout.positions.size, 3)
  const [alpha, beta, gamma] = nodes.map((node) => layout.positions.get(node.id))
  assert.ok(Math.abs(alpha.x - beta.x) >= 196 || Math.abs(alpha.y - beta.y) >= 84)
  assert.ok(Math.abs(beta.x - gamma.x) >= 196 || Math.abs(beta.y - gamma.y) >= 84)
})

test('directed dependencies are layered from source to target', () => {
  const resources = [
    { id: 'aws/s3/bucket/events', provider: 'aws', service: 's3', type: 'bucket', name: 'events' },
    { id: 'aws/sqs/queue/jobs', provider: 'aws', service: 'sqs', type: 'queue', name: 'jobs' },
  ]
  const links = [
    { from_id: 'aws/s3/bucket/events', to_id: 'aws/sqs/queue/jobs', link_type: 'triggers' },
  ]
  const { nodes, edges } = normalizeTopology(resources, links)
  const layout = layoutTopology(nodes, edges)

  const source = layout.positions.get('aws/s3/bucket/events')
  const target = layout.positions.get('aws/sqs/queue/jobs')
  assert.ok(source.x < target.x, 'source layer should sit before target layer')
})

test('normalization removes duplicate and filtered dangling links', () => {
  const resources = [
    { id: 'aws/s3/bucket/events', provider: 'aws', service: 's3', type: 'bucket', name: 'events' },
  ]
  const links = [
    { from_id: 'aws/s3/bucket/events', to_id: 'aws/sqs/queue/missing', link_type: 'triggers' },
    { from_id: 'aws/s3/bucket/events', to_id: 'aws/s3/bucket/events', link_type: 'references' },
  ]
  const { nodes, edges } = normalizeTopology(resources, links)
  assert.equal(nodes.length, 1)
  assert.equal(edges.length, 0)
})

test('drag clamping, edge clipping, and relationship descriptions are readable', () => {
  const clamped = clampTopologyPosition({ x: 0, y: 0 }, 1000, 800)
  assert.ok(clamped.x > 0)
  assert.ok(clamped.y > 0)

  const line = topologyEdgeEndpoints({ x: 100, y: 100 }, { x: 500, y: 100 })
  assert.ok(line.x1 > 100)
  assert.ok(line.x2 < 500)
  assert.equal(line.y1, 100)
  assert.equal(line.y2, 100)

  const curve = topologyEdgePath(line)
  assert.match(curve, /^M \d+(\.\d+)? \d+(\.\d+)? C/)

  assert.equal(relationshipLabel('triggers'), 'triggers')
  assert.equal(relationshipLabel('subscribes'), 'subscribes')
})

test('topology page wires pointer, touch, keyboard, inspection, and reset controls', async () => {
  const source = await readFile(topologyPage, 'utf8')
  assert.match(source, /onPointerDown=\{\(event\) => startDrag\(event, node\)\}/)
  assert.match(source, /onPointerMove=\{moveDrag\}/)
  assert.match(source, /touchAction: 'none'/)
  assert.match(source, /onKeyDown=\{\(event\) => moveWithKeyboard\(event, node\)\}/)
  assert.match(source, /topology\.dragHelp/)
  assert.match(source, /topology\.autoLayout/)
  assert.match(source, /topology\.outgoing/)
  assert.match(source, /topology\.incoming/)
  assert.match(source, /zoomIn/)
  assert.match(source, /zoomOut/)
  assert.match(source, /plan-graph/)
  assert.match(source, /boundContainers/)
})

test('normalizePlanGraphTopology converts plan nodes and edges correctly', () => {
  const planData = {
    nodes: [
      { id: 'aws_vpc.main', address: 'aws_vpc.main', name: 'main', type: 'aws_vpc', provider: 'aws', action: 'create' },
      { id: 'aws_subnet.web', address: 'aws_subnet.web', name: 'web', type: 'aws_subnet', provider: 'aws', action: 'create' },
    ],
    edges: [
      { id: 'aws_subnet.web->aws_vpc.main', from: 'aws_subnet.web', to: 'aws_vpc.main', type: 'references' },
    ],
  }
  const graph = normalizePlanGraphTopology(planData)
  assert.equal(graph.nodes.length, 2)
  assert.ok(graph.edges.length >= 1)
  const edge = graph.edges.find((e) => e.from === 'aws_subnet.web' && e.to === 'aws_vpc.main')
  assert.ok(edge)
  assert.equal(graph.nodes[0].action, 'create')
})

test('inferArchitecturalEdges extracts explicit dependencies and resource relationships', () => {
  const nodes = [
    {
      id: 'module.vpc.aws_nat_gateway.this',
      address: 'module.vpc.aws_nat_gateway.this',
      name: 'this',
      type: 'aws_nat_gateway',
      dependencies: ['module.vpc.aws_eip.nat', 'module.vpc.aws_subnet.public'],
      values: { allocation_id: 'eipalloc-123', subnet_id: 'subnet-456' }
    },
    {
      id: 'module.vpc.aws_eip.nat',
      address: 'module.vpc.aws_eip.nat',
      name: 'nat',
      type: 'aws_eip',
      values: { id: 'eipalloc-123' }
    },
    {
      id: 'module.vpc.aws_subnet.public',
      address: 'module.vpc.aws_subnet.public',
      name: 'public',
      type: 'aws_subnet',
      values: { id: 'subnet-456', vpc_id: 'vpc-789' }
    },
    {
      id: 'module.vpc.aws_vpc.this',
      address: 'module.vpc.aws_vpc.this',
      name: 'this',
      type: 'aws_vpc',
      values: { id: 'vpc-789' }
    }
  ]

  const edges = inferArchitecturalEdges(nodes)
  assert.ok(edges.length >= 3)
  const depEdge = edges.find((e) => e.from === 'module.vpc.aws_nat_gateway.this' && e.to === 'module.vpc.aws_eip.nat')
  assert.ok(depEdge)
  assert.equal(depEdge.type, 'depends_on')
})

test('computeBoundContainers generates boundary containers for VPC, AZ, Subnet, and ASG', () => {
  const nodes = [
    { id: 'aws_vpc.zerg', name: 'zerg', type: 'aws_vpc', values: { tags: { Name: 'ZergVPC' } } },
    { id: 'aws_subnet.pub1', name: 'pub1', type: 'aws_subnet', values: { vpc_id: 'aws_vpc.zerg', availability_zone: 'us-east-1a' } },
    { id: 'aws_instance.jumpbox', name: 'jumpbox', type: 'aws_instance', values: { subnet_id: 'aws_subnet.pub1', availability_zone: 'us-east-1a' } },
  ]
  const positions = new Map([
    ['aws_vpc.zerg', { x: 150, y: 150 }],
    ['aws_subnet.pub1', { x: 450, y: 150 }],
    ['aws_instance.jumpbox', { x: 750, y: 150 }],
  ])

  const containers = computeBoundContainers(nodes, positions)
  assert.ok(containers.length > 0)
  const types = containers.map((c) => c.type)
  assert.ok(types.includes('vpc') || types.includes('subnet') || types.includes('az'))
})

function rectanglesOverlap(a, b, gap = 0) {
  return Math.abs(a.x - b.x) * 2 < a.width + b.width + gap * 2 &&
    Math.abs(a.y - b.y) * 2 < a.height + b.height + gap * 2
}

test('parallel and opposing edges use deterministic separated lanes', () => {
  const positions = new Map([['a', { x: 200, y: 240 }], ['b', { x: 650, y: 240 }]])
  const edges = [
    { id: 'forward-references', from: 'a', to: 'b', type: 'references' },
    { id: 'forward-reads', from: 'a', to: 'b', type: 'reads' },
    { id: 'reverse-triggers', from: 'b', to: 'a', type: 'triggers' },
  ]
  const first = topologyEdgeRoutes(edges, positions)
  const second = topologyEdgeRoutes([...edges].reverse(), positions)

  assert.equal(new Set(first.map((route) => route.path)).size, 3)
  assert.deepEqual(first, edges.map((edge) => second.find((route) => route.id === edge.id)))
  for (const route of first) {
    assert.ok(route.line.x1 >= 305 && route.line.x1 <= 545)
    assert.ok(route.line.x2 >= 305 && route.line.x2 <= 545)
    assert.notEqual(route.line.x1, route.line.x2)
  }
})

test('vertical edges are clipped to card boundaries and retain visible direction', () => {
  const positions = new Map([['source', { x: 400, y: 120 }], ['target', { x: 400, y: 520 }]])
  const routes = topologyEdgeRoutes([
    { id: 'down', from: 'source', to: 'target', type: 'depends_on' },
    { id: 'up', from: 'target', to: 'source', type: 'references' },
  ], positions)

  assert.equal(new Set(routes.map((route) => route.path)).size, 2)
  assert.notEqual(routes[0].line.x1, routes[1].line.x1)
  for (const route of routes) {
    assert.ok(Math.abs(route.line.y1 - positions.get(route.from).y) >= TOPOLOGY_NODE_HEIGHT / 2)
    assert.ok(Math.abs(route.line.y2 - positions.get(route.to).y) >= TOPOLOGY_NODE_HEIGHT / 2)
    assert.equal(route.line.x1, route.line.x2)
  }
})

test('dense edge labels avoid cards, other labels, and container titles', () => {
  const positions = new Map([
    ['a', { x: 160, y: 180 }],
    ['b', { x: 520, y: 180 }],
    ['c', { x: 880, y: 180 }],
    ['unrelated', { x: 520, y: 400 }],
  ])
  const edges = [
    { id: 'ab-1', from: 'a', to: 'b', type: 'references' },
    { id: 'ab-2', from: 'a', to: 'b', type: 'depends_on' },
    { id: 'ba', from: 'b', to: 'a', type: 'reads' },
    { id: 'ac', from: 'a', to: 'c', type: 'triggers' },
    { id: 'vertical', from: 'b', to: 'unrelated', type: 'subscribes' },
  ]
  const containers = [{ id: 'network', x: 390, y: 310, badge: 'VPC', title: 'Production network' }]
  const routes = topologyEdgeRoutes(edges, positions, containers)
  const cardBoxes = [...positions.values()].map((point) => ({ ...point, width: TOPOLOGY_NODE_WIDTH, height: TOPOLOGY_NODE_HEIGHT }))
  const titleBox = { x: 555, y: 322, width: 210, height: 22 }

  for (const route of routes) {
    for (const card of cardBoxes) assert.equal(rectanglesOverlap(route.label, card, 4), false, `${route.id} crosses a card`)
    assert.equal(rectanglesOverlap(route.label, titleBox), false, `${route.id} crosses a container title`)
  }
  for (let i = 0; i < routes.length; i++) {
    for (let j = i + 1; j < routes.length; j++) {
      assert.equal(rectanglesOverlap(routes[i].label, routes[j].label, 6), false, `${routes[i].id} overlaps ${routes[j].id}`)
    }
  }
})

test('connection inspector exposes complete wrapped source and target IDs', async () => {
  const source = await readFile(topologyPage, 'utf8')
  assert.match(source, /Source/)
  assert.match(source, /Target/)
  assert.match(source, /\{edge\.from\}/)
  assert.match(source, /\{edge\.to\}/)
  assert.match(source, /break-all/)
  assert.match(source, /topologyEdgeRoutes\(edges, positions, boundContainers\)/)
})
