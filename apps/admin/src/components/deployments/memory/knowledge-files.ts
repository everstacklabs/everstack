import type { NewDocument } from '@/server/memory'

const TEXT_FILE = /\.(txt|md|markdown)$/i
/** The gateway refuses more than 8 MB of content in one call. */
export const MAX_FILE_BYTES = 8 << 20

/**
 * Dropped files, read in the browser. Each .txt or .md file becomes one
 * document whose source is its file name; anything else is turned away with
 * a reason, so nothing is sent that the user did not mean to.
 */
export async function readKnowledgeFiles(files: File[]): Promise<{ documents: NewDocument[]; refused: string[] }> {
    const documents: NewDocument[] = []
    const refused: string[] = []
    for (const file of files) {
        if (!TEXT_FILE.test(file.name)) {
            refused.push(`${file.name} is not a .txt or .md file`)
            continue
        }
        if (file.size > MAX_FILE_BYTES) {
            refused.push(`${file.name} is larger than 8 MB`)
            continue
        }
        const content = (await file.text()).trim()
        if (!content) {
            refused.push(`${file.name} is empty`)
            continue
        }
        documents.push({ source: file.name, content })
    }
    return { documents, refused }
}

/** About how many passages a text becomes at this passage size. */
export function passageEstimate(text: string, chunkSize: number): number {
    const length = text.trim().length
    return length === 0 ? 0 : Math.max(1, Math.ceil(length / chunkSize))
}
