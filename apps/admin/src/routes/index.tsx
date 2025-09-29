import { Link, createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/')({
  component: App,
})

function App() {
  return (
    <div className="text-center">
      <header className="min-h-[60vh] flex flex-col items-center justify-center  text-brand-main-50 text-[calc(10px+2vmin)] rounded-md">
        <p>
          Edit <code>src/routes/index.tsx</code> and save to reload.
        </p>
        <Link
          to='/keys'
          rel="noopener noreferrer"
        >
          Keys
        </Link>
        <a
          className="text-[#61dafb] hover:underline"
          href="https://reactjs.org"
          target="_blank"
          rel="noopener noreferrer"
        >
          Learn React
        </a>
        <a
          className="text-[#61dafb] hover:underline"
          href="https://tanstack.com"
          target="_blank"
          rel="noopener noreferrer"
        >
          Learn TanStack
        </a>
      </header>
    </div>
  )
}
