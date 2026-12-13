import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute('/evaluations/prompt-partials')({
  beforeLoad: () => {
    throw redirect({ to: '/evaluations/prompts-library', replace: true })
  },
})
