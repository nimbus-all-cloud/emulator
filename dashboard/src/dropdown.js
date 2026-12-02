// Pure keyboard-navigation helper shared with regression tests.
export function nextDropdownIndex(length, current, key) {
  if (length <= 0) return -1
  if (key === 'Home') return 0
  if (key === 'End') return length - 1
  if (key === 'ArrowDown') return current < 0 ? 0 : (current + 1) % length
  if (key === 'ArrowUp') return current < 0 ? length - 1 : (current - 1 + length) % length
  return current
}
