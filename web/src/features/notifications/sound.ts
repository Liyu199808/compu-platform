type AudioContextCtor = typeof AudioContext

let context: AudioContext | null = null
let unavailable = false

function getAudioContextCtor(): AudioContextCtor | null {
  if (typeof window === 'undefined') return null
  if (typeof AudioContext !== 'undefined') return AudioContext
  const legacy = window as Window & { webkitAudioContext?: AudioContextCtor }
  return legacy.webkitAudioContext ?? null
}

function ensureContext(): AudioContext | null {
  if (context) return context
  if (unavailable) return null

  const Ctor = getAudioContextCtor()
  if (!Ctor) {
    unavailable = true
    return null
  }

  try {
    context = new Ctor()
  } catch {
    unavailable = true
    return null
  }
  return context
}

/** 在用户手势内创建/恢复 AudioContext；不支持时静默。 */
export function unlockAudio(): void {
  const ctx = ensureContext()
  if (!ctx || ctx.state !== 'suspended') return
  void ctx.resume().catch(() => {
    // 自动播放策略拒绝时保持静默，下一次手势会再尝试。
  })
}

/**
 * 注册一次性的音频解锁监听；返回清理函数，兼容 StrictMode 的重复挂载。
 */
export function installAudioUnlock(): () => void {
  const cleanup = () => {
    window.removeEventListener('pointerdown', handleGesture, true)
    window.removeEventListener('keydown', handleGesture, true)
  }

  function handleGesture(): void {
    unlockAudio()
    cleanup()
  }

  window.addEventListener('pointerdown', handleGesture, true)
  window.addEventListener('keydown', handleGesture, true)
  return cleanup
}

/** 两个短音组成的完成提示音；只在 AudioContext 已运行时播放。 */
export function playCompletionChime(): void {
  const ctx = ensureContext()
  if (!ctx) return
  if (ctx.state !== 'running') {
    // 尚未解锁就保持静默，避免在后台创建被挂起的音频。
    void ctx.resume().catch(() => {})
    return
  }

  const now = ctx.currentTime
  const master = ctx.createGain()
  master.gain.setValueAtTime(0.0001, now)
  master.gain.exponentialRampToValueAtTime(0.12, now + 0.02)
  master.gain.exponentialRampToValueAtTime(0.0001, now + 0.46)
  master.connect(ctx.destination)

  const notes = [
    { frequency: 880, offset: 0 },
    { frequency: 1174.66, offset: 0.12 },
  ]

  for (const note of notes) {
    const oscillator = ctx.createOscillator()
    oscillator.type = 'sine'
    oscillator.frequency.setValueAtTime(note.frequency, now + note.offset)

    const gain = ctx.createGain()
    gain.gain.setValueAtTime(0.0001, now + note.offset)
    gain.gain.linearRampToValueAtTime(0.9, now + note.offset + 0.01)
    gain.gain.exponentialRampToValueAtTime(0.0001, now + note.offset + 0.2)

    oscillator.connect(gain)
    gain.connect(master)
    oscillator.start(now + note.offset)
    oscillator.stop(now + note.offset + 0.22)
  }
}
