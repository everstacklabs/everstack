// Each example is a complete program. The runner sends one row to stdin and
// parses the program's stdout as a single JSON value.
const matchText = `const actual = text(row.output)
const expected = text(row.expected_output)
const match = expected !== '' && actual === expected
const reason = !expected
  ? 'Add a reference answer to compare.'
  : match ? 'Answers match.' : 'Answers differ.'

console.log(JSON.stringify({ score: match ? 1 : 0, reason }))`

export const codeExamples = {
  python: `import json
import sys

row = json.load(sys.stdin)

def text(answer):
    if isinstance(answer, dict):
        answer = answer.get("content")
    return answer.strip() if isinstance(answer, str) else ""

actual = text(row["output"])
expected = text(row["expected_output"])
match = bool(expected) and actual == expected
reason = "Answers match." if match else "Answers differ."
if not expected:
    reason = "Add a reference answer to compare."

print(json.dumps({"score": int(match), "reason": reason}))`,
  javascript: `const { readFileSync } = require('node:fs')
const row = JSON.parse(readFileSync(0, 'utf8'))

function text(answer) {
  const value = typeof answer === 'string' ? answer : answer?.content
  return typeof value === 'string' ? value.trim() : ''
}

${matchText}`,
  typescript: `const { readFileSync } = require('node:fs')
type Answer = string | { content?: unknown } | null
type Row = { output: Answer, expected_output: Answer }
const row: Row = JSON.parse(readFileSync(0, 'utf8'))

function text(answer: Answer): string {
  const value = typeof answer === 'string' ? answer : answer?.content
  return typeof value === 'string' ? value.trim() : ''
}

${matchText}`,
}

export type CodeLanguage = keyof typeof codeExamples
