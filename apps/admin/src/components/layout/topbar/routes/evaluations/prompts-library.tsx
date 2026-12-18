import { type ActionGroup } from '@/components/layout/topbar/types'

// The page draws its own row (Prompts / Verdicts views, search, Filter,
// Compare, New prompt, and the verdict time scope): see
// routes/evaluations/prompts-library.tsx. No title: where the product tabs
// leave this page out, the Prompts view already names it, and a title
// would crowd the row on a phone.
export const EvaluationsPromptsLibraryActions: ActionGroup[] = []
