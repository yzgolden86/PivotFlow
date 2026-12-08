export function createReadRefreshGate() {
  let mounted = true
  return {
    mount() {
      mounted = true
      return () => { mounted = false }
    },
    refresh(read: () => void): boolean {
      if (!mounted) return false
      read()
      return true
    },
  }
}
