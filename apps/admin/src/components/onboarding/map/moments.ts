// The moments: what the map does when a milestone lands. This layer is
// imperative and owns no state. It finds elements by their `data-ob` name,
// plays motion on them with WAAPI and rAF, and calls `settle()` at the
// point where the new state should appear. React draws the state.
//
// Motion decisions (animate skill):
//  - Tier: rare and first-time, so travel and delight are allowed. Each
//    moment stays under 2.5 s and never blocks the rail.
//  - Purpose: explanation (where a request goes) and feedback (it landed).
//  - Tool: WAAPI for one-shot transforms and opacity, rAF only for packets
//    that follow an SVG path.
//  - Curves: the strong ease-out for anything arriving, the strong
//    ease-in-out for anything travelling across the map.
//  - Reduced motion: no travel at all. The state change lands at once and
//    the surfaces fade through their own colour transitions.
import { AGENT_CONNECTED } from '@/lib/onboarding-map/progress'

const EASE_OUT = 'cubic-bezier(0.23, 1, 0.32, 1)'
const EASE_IN_OUT = 'cubic-bezier(0.77, 0, 0.175, 1)'
const SVG_NS = 'http://www.w3.org/2000/svg'

// Tokens, so every transient mark follows the theme.
const WIRE = 'var(--es-info)'
const OK = 'var(--es-ok)'

// The strong ease-in-out as a function, for packets on a path.
function bezier(p1x: number, p1y: number, p2x: number, p2y: number) {
  return (t: number) => {
    let lo = 0
    let hi = 1
    let u = t
    for (let i = 0; i < 24; i++) {
      u = (lo + hi) / 2
      const x = 3 * (1 - u) ** 2 * u * p1x + 3 * (1 - u) * u ** 2 * p2x + u ** 3
      if (x < t) lo = u
      else hi = u
    }
    return 3 * (1 - u) ** 2 * u * p1y + 3 * (1 - u) * u ** 2 * p2y + u ** 3
  }
}
const easeInOut = bezier(0.77, 0, 0.175, 1)

export interface MomentContext {
  // Lit before this moment started.
  has: (id: string) => boolean
  // Which provider row a model call goes to.
  provider: number
  // Agents were waiting on a model key when this moment started.
  agentsLocked: boolean
}

export interface MomentEngine {
  play: (id: string, ctx: MomentContext, settle: () => void) => Promise<void>
  // The burst when a whole track is done.
  burst: (name: string) => Promise<void>
  ripple: (name: string, ok?: boolean) => void
  // One quiet packet for the finished map.
  ambient: () => void
  dispose: () => void
}

interface EngineOptions {
  reduced: boolean
  // Scale of the drawing, for effects that fly between it and the page.
  toast: (text: string) => void
}

export function createMomentEngine(root: HTMLElement, opts: EngineOptions): MomentEngine {
  const { reduced } = opts
  let disposed = false
  const transient = new Set<Element>()
  const timers = new Map<ReturnType<typeof setTimeout>, () => void>()

  const find = <T extends Element = HTMLElement>(name: string): T | null =>
    root.querySelector<T>(`[data-ob="${name}"]`)
  const fx = () => find('fx')

  const sleep = (ms: number) =>
    new Promise<void>((resolve) => {
      if (reduced || disposed) return resolve()
      const t = setTimeout(() => {
        timers.delete(t)
        resolve()
      }, ms)
      timers.set(t, resolve)
    })

  const track = <T extends Element>(el: T): T => {
    transient.add(el)
    return el
  }
  const drop = (el: Element) => {
    transient.delete(el)
    el.remove()
  }

  // WAAPI, resolved when it ends. Under reduced motion only opacity moves,
  // over 200 ms; where there is no WAAPI (old browsers, tests) it resolves
  // at once.
  const animate = (
    el: Element | null,
    frames: Keyframe[],
    duration: number,
    easing = EASE_OUT,
  ): Promise<void> => {
    if (!el || disposed || typeof el.animate !== 'function') return Promise.resolve()
    const hasOpacity = frames.some((f) => f.opacity !== undefined)
    if (reduced && !hasOpacity) return Promise.resolve()
    const kf = reduced ? frames.map((f) => ({ opacity: f.opacity ?? 1 })) : frames
    const a = el.animate(kf, { duration: reduced ? 200 : duration, easing: reduced ? 'linear' : easing })
    return a.finished.then(
      () => undefined,
      () => undefined,
    )
  }

  const wire = (name: string) => find<SVGPathElement>(`w-${name}`)
  const length = (p: SVGPathElement | null): number =>
    p && typeof p.getTotalLength === 'function' ? p.getTotalLength() : 0

  // Draws a wire in, in the accent colour. The inline stroke holds until
  // React lights the wire for good; `release` hands it back.
  const drawn: SVGPathElement[] = []
  const drawWire = async (name: string, ms = 480) => {
    const p = wire(name)
    if (!p || disposed) return
    p.style.stroke = WIRE
    p.style.strokeWidth = '2'
    p.style.opacity = '1'
    drawn.push(p)
    const L = length(p)
    if (reduced || !L || typeof p.animate !== 'function') return
    const dash = p.style.strokeDasharray
    p.style.strokeDasharray = String(L)
    await p
      .animate([{ strokeDashoffset: L }, { strokeDashoffset: 0 }], {
        duration: ms,
        easing: EASE_IN_OUT,
      })
      .finished.catch(() => undefined)
    p.style.strokeDasharray = dash
  }
  const release = () => {
    for (const p of drawn.splice(0)) {
      p.style.stroke = ''
      p.style.strokeWidth = ''
      p.style.opacity = ''
      p.style.strokeDasharray = ''
    }
  }

  // A dot with a short tail, travelling a wire.
  const packet = (
    name: string,
    { ms = 560, reverse = false, ok = false, r = 4.5 } = {},
  ): Promise<void> =>
    new Promise((resolve) => {
      const p = wire(name)
      const layer = find<SVGGElement>('packets')
      const L = length(p)
      if (reduced || disposed || !p || !layer || !L || typeof requestAnimationFrame !== 'function') {
        return resolve()
      }
      const color = ok ? OK : WIRE
      const dot = (radius: number, opacity: number) => {
        const c = document.createElementNS(SVG_NS, 'circle')
        c.setAttribute('r', String(radius))
        c.setAttribute('opacity', String(opacity))
        c.style.fill = color
        layer.append(c)
        return track(c)
      }
      const halo = dot(r * 2, 0.18)
      const tail = [0.035, 0.07, 0.105].map((lag, k) => ({
        el: dot(r * (0.8 - k * 0.18), 0.5 - k * 0.15),
        lag,
      }))
      const head = dot(r, 1)
      const at = (e: number) => p.getPointAtLength(L * (reverse ? 1 - e : e))
      const place = (el: Element, pt: { x: number; y: number }) => {
        el.setAttribute('cx', String(pt.x))
        el.setAttribute('cy', String(pt.y))
      }
      const t0 = performance.now()
      const step = (now: number) => {
        if (disposed) return resolve()
        const t = Math.min(1, (now - t0) / ms)
        const e = easeInOut(t)
        const pt = at(e)
        place(head, pt)
        place(halo, pt)
        for (const { el, lag } of tail) place(el, at(Math.max(0, e - lag)))
        if (t < 1) {
          requestAnimationFrame(step)
          return
        }
        drop(halo)
        tail.forEach(({ el }) => drop(el))
        void animate(head, [{ opacity: 1 }, { opacity: 0 }], 200).then(() => drop(head))
        resolve()
      }
      requestAnimationFrame(step)
    })

  // A transient box over a node, in the drawing's coordinates.
  const overlay = (name: string, className: string): HTMLElement | null => {
    const node = find(name)
    const layer = fx()
    if (!node || !layer || disposed) return null
    const el = document.createElement('div')
    el.className = className
    el.style.left = `${node.offsetLeft}px`
    el.style.top = `${node.offsetTop}px`
    el.style.width = `${node.offsetWidth}px`
    el.style.height = `${node.offsetHeight}px`
    layer.append(el)
    return track(el)
  }

  const ripple = (name: string, ok = false) => {
    if (reduced) return
    const el = overlay(name, 'pointer-events-none absolute rounded-xl')
    if (!el) return
    el.style.boxShadow = `0 0 0 2px ${ok ? OK : WIRE}`
    void animate(
      el,
      [
        { opacity: 0.9, transform: 'scale(1)' },
        { opacity: 0, transform: 'scale(1.06)' },
      ],
      620,
    ).then(() => drop(el))
  }

  const pulse = (name: string) =>
    animate(
      find(name),
      [{ transform: 'scale(1)' }, { transform: 'scale(1.025)' }, { transform: 'scale(1)' }],
      420,
    )

  const gatewayHit = () => {
    ripple('n-gw')
    void pulse('n-gw')
  }

  // "+1" rising off the node that just lit.
  const plusOne = (name: string) => {
    if (reduced) return
    const node = find(name)
    const layer = fx()
    if (!node || !layer || disposed) return
    const el = document.createElement('span')
    el.className =
      'pointer-events-none absolute z-10 whitespace-nowrap font-head text-sm font-semibold'
    el.style.color = OK
    el.textContent = '+1 lit'
    el.style.left = `${node.offsetLeft + node.offsetWidth - 48}px`
    el.style.top = `${node.offsetTop - 8}px`
    layer.append(track(el))
    void animate(
      el,
      [
        { opacity: 0, transform: 'translateY(4px)' },
        { opacity: 1, transform: 'translateY(-6px)', offset: 0.3 },
        { opacity: 0, transform: 'translateY(-24px)' },
      ],
      1200,
    ).then(() => drop(el))
  }

  // The progress pip for a step pops as the step lands.
  const pipPop = (id: string) =>
    animate(find(`pip-${id}`), [{ transform: 'scaleY(2.4)' }, { transform: 'none' }], 460)

  // An icon in an ink disc, thrown in an arc between two points of the
  // drawing. The icon is cloned from a template React renders.
  const fly = async (
    icon: 'key' | 'mail',
    from: { x: number; y: number },
    to: { x: number; y: number },
    ms = 1000,
  ) => {
    const tpl = find(`tpl-${icon}`)
    const layer = fx()
    if (reduced || disposed || !tpl || !layer) return
    const el = tpl.cloneNode(true) as HTMLElement
    el.removeAttribute('data-ob')
    el.hidden = false
    el.style.left = `${from.x - 14}px`
    el.style.top = `${from.y - 14}px`
    layer.append(track(el))
    const dx = to.x - from.x
    const dy = to.y - from.y
    await animate(
      el,
      [
        { transform: 'translate(0,0) scale(.9)', opacity: 0 },
        { transform: `translate(${dx * 0.5}px,${dy * 0.5 - 90}px) scale(1)`, opacity: 1, offset: 0.5 },
        { transform: `translate(${dx}px,${dy}px) scale(.7)`, opacity: 1, offset: 0.9 },
        { transform: `translate(${dx}px,${dy}px) scale(.6)`, opacity: 0 },
      ],
      ms,
      EASE_IN_OUT,
    )
    drop(el)
  }

  const center = (name: string): { x: number; y: number } | null => {
    const n = find(name)
    return n ? { x: n.offsetLeft + n.offsetWidth / 2, y: n.offsetTop + n.offsetHeight / 2 } : null
  }
  const point = (name: string): { x: number; y: number } => {
    const n = find(name)
    return { x: Number(n?.dataset.x ?? 0), y: Number(n?.dataset.y ?? 0) }
  }

  const burst = async (name: string) => {
    const c = center(name)
    const layer = fx()
    if (reduced || disposed || !c || !layer) return
    await Promise.all(
      Array.from({ length: 14 }, (_, i) => {
        const el = document.createElement('span')
        el.className = 'pointer-events-none absolute size-[7px] rounded-full'
        el.style.background = OK
        el.style.left = `${c.x - 3.5}px`
        el.style.top = `${c.y - 3.5}px`
        layer.append(track(el))
        const a = (i / 14) * Math.PI * 2
        const reach = i % 2 ? 28 : 44
        return animate(
          el,
          [
            { transform: 'translate(0,0) scale(1)', opacity: 1 },
            {
              transform: `translate(${Math.cos(a) * reach}px,${Math.sin(a) * reach}px) scale(.5)`,
              opacity: 0,
            },
          ],
          720,
        ).then(() => drop(el))
      }),
    )
  }

  // ── One moment per milestone ───────────────────────────────────────────
  // Each returns the node the "+1" rises from.
  type Moment = (ctx: MomentContext, settle: () => void) => Promise<string>

  const moments: Record<string, Moment> = {
    // The console's own request: through the gateway, out to the provider,
    // and the reply comes back green.
    async r1(ctx, settle) {
      const p = `p${ctx.provider}`
      gatewayHit()
      await drawWire(p, 360)
      await packet(p, { ms: 560 })
      ripple(`n-${p}`)
      await packet(p, { ms: 460, reverse: true, ok: true })
      settle()
      ripple('n-gw', true)
      return 'n-gw'
    },
    // The first call from the user's own code arrives from outside the map.
    async r2(ctx, settle) {
      const p = `p${ctx.provider}`
      await packet('out', { ms: 420 })
      ripple('n-app', true)
      await packet('route', { ms: 520 })
      ripple('n-gw')
      await packet(p, { ms: 520 })
      await packet(p, { ms: 420, reverse: true, ok: true })
      await packet('route', { ms: 380, reverse: true, ok: true })
      settle()
      return 'n-app'
    },
    // The key flies into its provider; agents unlock if they were waiting.
    async r3(ctx, settle) {
      const target = `n-p${ctx.provider}`
      const to = center(target)
      if (to) await fly('key', point('outside'), to, 1050)
      ripple(target, true)
      settle()
      if (ctx.agentsLocked) {
        await sleep(200)
        ripple('n-agent')
        await animate(
          find('n-agent'),
          [
            { transform: 'scale(.97)', opacity: 0.6 },
            { transform: 'none', opacity: 1 },
          ],
          380,
        )
        opts.toast('Agents unlocked by your key')
      }
      return target
    },
    // Spans stream down the dashed wire.
    async t1(_ctx, settle) {
      const w = wire('trace')
      if (w) {
        w.style.stroke = WIRE
        drawn.push(w)
      }
      await Promise.all(
        [0, 180, 360, 540].map((d) => sleep(d).then(() => packet('trace', { ms: 560, r: 3.5 }))),
      )
      ripple('n-gw')
      settle()
      ripple('n-app', true)
      return 'n-app'
    },
    async t2(_ctx, settle) {
      await packet('trace', { ms: 520, reverse: true, r: 3.5 })
      ripple('n-app')
      settle()
      return 'n-app'
    },
    // The alert email leaves the gateway.
    async t3(_ctx, settle) {
      const from = center('n-gw')
      if (from) await fly('mail', from, point('away'), 900)
      settle()
      ripple('n-gw', true)
      return 'n-gw'
    },
    // The wire draws down and the sandbox opens.
    async s1(_ctx, settle) {
      await drawWire('sand', 460)
      await packet('sand', { ms: 420 })
      settle()
      // The node has just grown: reveal the new part instead of popping it.
      void animate(
        find('n-sand'),
        [
          { clipPath: 'inset(0 0 44px 0 round 12px)' },
          { clipPath: 'inset(0 0 0 0 round 12px)' },
        ],
        380,
      )
      ripple('n-sand', true)
      return 'n-sand'
    },
    async s2(_ctx, settle) {
      await packet('sand', { ms: 420 })
      settle()
      ripple('n-sand', true)
      return 'n-sand'
    },
    async s3(_ctx, settle) {
      ripple('n-sand')
      await sleep(300)
      settle()
      return 'n-sand'
    },
    async a1(_ctx, settle) {
      await drawWire('agent', 440)
      settle()
      ripple('n-agent', true)
      return 'n-agent'
    },
    // One run tours the map: the model, a tool in the sandbox, and home.
    async a2(ctx, settle) {
      const p = `p${ctx.provider}`
      await packet('agent', { ms: 440, reverse: true })
      ripple('n-gw')
      await packet(p, { ms: 460 })
      ripple(`n-${p}`)
      await packet(p, { ms: 400, reverse: true, ok: true })
      if (ctx.has('s1')) {
        await packet('sand', { ms: 380 })
        ripple('n-sand')
        await packet('sand', { ms: 340, reverse: true, ok: true })
      }
      await packet('agent', { ms: 400, ok: true })
      settle()
      ripple('n-agent', true)
      return 'n-agent'
    },
    // A call from outside lands on the agent.
    async a3(_ctx, settle) {
      await drawWire('hook', 460)
      await packet('hook', { ms: 520 })
      settle()
      ripple('n-agent', true)
      return 'n-agent'
    },
    // The coding agent gets its own wire into the gateway.
    async [AGENT_CONNECTED](_ctx, settle) {
      await pulse('n-cc')
      await drawWire('mcp', 480)
      await packet('mcp', { ms: 560 })
      gatewayHit()
      await packet('mcp', { ms: 480, reverse: true, ok: true })
      settle()
      ripple('n-cc', true)
      return ''
    },
  }

  return {
    async play(id, ctx, settle) {
      const moment = moments[id]
      let from = ''
      try {
        if (moment && !disposed) from = await moment(ctx, settle)
      } finally {
        settle()
        release()
      }
      if (disposed || !from) return
      plusOne(from)
      void pipPop(id)
    },
    burst,
    ripple,
    ambient() {
      if (reduced || disposed) return
      const roll = Math.random()
      if (roll < 0.6) void packet('route', { ms: 700 }).then(() => packet('p0', { ms: 700 }))
      else if (roll < 0.8) void packet('agent', { ms: 700, reverse: true })
      else void packet('sand', { ms: 600 })
    },
    dispose() {
      disposed = true
      for (const [t, resolve] of timers) {
        clearTimeout(t)
        resolve()
      }
      timers.clear()
      for (const el of transient) el.remove()
      transient.clear()
      release()
    },
  }
}
