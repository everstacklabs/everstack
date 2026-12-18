// The words for each step: where it happens, why it matters, what the map
// does when it works, and what to check when nothing arrives. The actions
// themselves (buttons, fields, snippets) live in step-actions.tsx.
import type { Coach } from './map-canvas'

export type Where = 'here' | 'code' | 'term' | 'provider' | 'runs' | 'tab'

export const WHERE: Record<Where, string> = {
  here: 'Here, in this console',
  code: "In your app's code",
  term: 'In a terminal',
  provider: "On your provider's site, then here",
  runs: 'Where your app runs',
  tab: 'In a new browser tab',
}

export interface StepContext {
  // The instance has free requests, so the first one needs no key.
  trial: boolean
  // The provider row model calls go to.
  provider: number
}

export interface StepCopy {
  title: string
  time: string
  where: Where
  why: (ctx: StepContext) => string
  // "When it works": what the map does.
  then: string
  // "Nothing happening?"
  stuck?: string[]
  // The node the moment plays on.
  watch: (ctx: StepContext) => Coach['target']
  // The line under a finished step.
  done: string
  // A step that must be done first.
  needs?: string
}

const fixed = (s: string) => () => s
const node = (target: Coach['target']) => () => target

export const STEPS: Record<string, StepCopy> = {
  r1: {
    title: 'Send one request',
    time: '10 seconds',
    where: 'here',
    why: ({ trial }) =>
      trial
        ? 'See a reply, how fast it came and which model answered. It runs on your free requests, so no key yet.'
        : 'See a reply, how fast it came and which model answered.',
    then: 'A dot travels from your gateway to the model provider and back, and the gateway lights up.',
    watch: node('n-gw'),
    done: 'First request answered',
  },
  r2: {
    title: 'Send one from your code',
    time: 'about 2 minutes',
    where: 'code',
    why: fixed('Your own app, calling through your gateway. This is the step that makes it real.'),
    then: 'A dot comes in from outside the map, and your app gets a Live badge.',
    stuck: [
      'The base URL must end in /v1.',
      'Restart your app after setting the variable, so it picks up the key.',
      'Calls still go straight to your provider? Check you edited the client your app actually uses.',
    ],
    watch: node('n-app'),
    done: 'Your code called through the gateway',
  },
  r3: {
    title: 'Add your own model key',
    time: 'about 1 minute',
    where: 'provider',
    why: ({ trial }) =>
      trial
        ? "Free requests run out. Your own key keeps your app running at your provider's prices, and unlocks Agents."
        : 'Your own key lets the gateway route to your provider, and unlocks Agents.',
    then: 'The key flies into its provider on the map, and Agents unlock.',
    stuck: [
      'The provider says 401: the key was cut off when copying, or it was deleted.',
      'The provider says 429: that account has no credit yet.',
    ],
    watch: ({ provider }) => `n-p${provider}`,
    done: 'Provider key saved',
  },
  t1: {
    title: 'Send your first trace',
    time: 'about 3 minutes',
    where: 'runs',
    why: fixed('See every step your app takes, from any framework, without changing its code.'),
    then: 'The dashed wire from your app fills with dots, and your app gets a Traced badge.',
    stuck: [
      'Use https and no path on the endpoint. The exporter adds /v1/traces itself.',
      'The header is one value: Authorization=Bearer%20 followed by your key, with no spaces.',
    ],
    watch: node('n-app'),
    done: 'Spans arriving',
  },
  t2: {
    title: 'Open the trace',
    time: '30 seconds',
    where: 'here',
    why: fixed('One request, step by step: what ran, how long each part took, what it cost.'),
    then: 'A dot runs back along the trace wire to your app.',
    watch: node('n-app'),
    done: 'Trace opened',
    needs: 't1',
  },
  t3: {
    title: 'Get an email when errors start',
    time: '5 seconds',
    where: 'here',
    why: fixed(
      'One rule watches your error rate and emails you when it climbs. You hear about a problem before your users tell you.',
    ),
    then: 'An envelope leaves your gateway, and its alert light turns on.',
    watch: node('n-gw'),
    done: 'Error alerts on',
  },
  s1: {
    title: 'Start a sandbox',
    time: 'about 10 seconds',
    where: 'here',
    why: fixed('A Linux machine in seconds, for running code safely. No model key needed.'),
    then: 'A wire draws down from your gateway, and the Sandboxes box opens into a terminal.',
    watch: node('n-sand'),
    done: 'Sandbox started',
  },
  s2: {
    title: 'Run a command',
    time: '10 seconds',
    where: 'here',
    why: fixed('Anything you would run on your laptop runs here, away from your machine.'),
    then: 'A dot runs down to the sandbox, and the command shows on its box.',
    watch: node('n-sand'),
    done: 'Command ran',
    needs: 's1',
  },
  s3: {
    title: 'Open the full terminal',
    time: '10 seconds',
    where: 'tab',
    why: fixed('A whole shell in your browser, with files and network rules.'),
    then: 'The Sandboxes box pulses, and this step ticks.',
    watch: node('n-sand'),
    done: 'Terminal opened',
    needs: 's1',
  },
  a1: {
    title: 'Create the agent',
    time: '20 seconds',
    where: 'here',
    why: fixed(
      'An agent answers with tools: it can search, run code and call your APIs. It runs on your model key.',
    ),
    then: "A wire draws from your gateway to Agents, and the box takes your agent's name.",
    watch: node('n-agent'),
    done: 'Agent created',
  },
  a2: {
    title: 'Run it once',
    time: '30 seconds',
    where: 'here',
    why: fixed('Send it a message the way a customer would, and read what comes back.'),
    then: 'One dot tours the map: out to the model, into your sandbox if you have one, and home.',
    watch: node('n-agent'),
    done: 'First run finished',
    needs: 'a1',
  },
  a3: {
    title: 'Call it from anywhere',
    time: 'about 1 minute',
    where: 'term',
    why: fixed('A webhook lets your other tools start the agent: a form, a CRM, a cron job.'),
    then: 'A new wire comes in from outside the map and lands on your agent.',
    stuck: ['A 401 means the signature did not match. Sign the exact body you send.'],
    watch: node('n-agent'),
    done: 'Webhook called',
    needs: 'a1',
  },
}
