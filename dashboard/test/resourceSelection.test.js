import assert from 'node:assert/strict'
import test from 'node:test'

import {
  getSelectedResources,
  reconcileResourceSelection,
  toggleResourceSelection,
  toggleVisibleResourceSelection,
} from '../src/resourceSelection.js'

const resources = [
  { id: 'aws/s3/bucket/assets', name: 'assets' },
  { provider: 'aws', service: 'sqs', type: 'queue', name: 'jobs' },
  {
    provider: 'gcp',
    service: 'pubsub',
    type: 'subscription',
    name: 'projects/nimbus-project/subscriptions/events',
  },
]

test('select all adds every visible resource without mutating the current selection', () => {
  const original = new Set(['azure/blob/container/existing'])
  const selected = toggleVisibleResourceSelection(original, resources.slice(0, 2), true)

  assert.deepEqual([...original], ['azure/blob/container/existing'])
  assert.deepEqual([...selected].sort(), [
    'aws/s3/bucket/assets',
    'aws/sqs/queue/jobs',
    'azure/blob/container/existing',
  ])
})

test('deselect all removes only visible resources', () => {
  const selected = new Set([
    'aws/s3/bucket/assets',
    'aws/sqs/queue/jobs',
    'gcp/storage/bucket/archive',
  ])
  const next = toggleVisibleResourceSelection(selected, resources.slice(0, 2), false)
  assert.deepEqual([...next], ['gcp/storage/bucket/archive'])
})

test('individual selection and reconciliation retain only live resource ids', () => {
  const selected = toggleResourceSelection(new Set(), 'aws/s3/bucket/assets', true)
  const withDeleted = toggleResourceSelection(selected, 'aws/sqs/queue/deleted', true)
  const reconciled = reconcileResourceSelection(withDeleted, resources)

  assert.deepEqual([...reconciled], ['aws/s3/bucket/assets'])
  assert.deepEqual(getSelectedResources(resources, reconciled), [resources[0]])
})

test('selection supports canonical resource names containing slashes', () => {
  const selected = toggleVisibleResourceSelection(new Set(), [resources[2]], true)
  assert.equal(
    selected.has('gcp/pubsub/subscription/projects/nimbus-project/subscriptions/events'),
    true
  )
})
