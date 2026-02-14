import { defineConfig, loadEnv } from 'vite'
import viteReact from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

import { tanstackRouter } from '@tanstack/router-plugin/vite'
import { resolve } from 'node:path'

// https://vitejs.dev/config/
export default defineConfig(({ mode }) => {
  // Load env file based on mode (development, production, etc.)
  const env = loadEnv(mode, process.cwd(), '')




  return {
    plugins: [
      tanstackRouter({ autoCodeSplitting: true }),
      viteReact(),
      tailwindcss(),
    ],
    // optimizeDeps: {
    //   include: ['monaco-yaml', 'monaco-editor'],
    // },
    resolve: {
      alias: {
        '@': resolve(__dirname, './src'),
      },
    },
    server: {
      strictPort: true,
      // Allow requests from the Go server proxy
      cors: true,
      proxy: {
      },
      fs: {
        // Allow importing files from monorepo packages
        allow: [resolve(__dirname, '../../')],
      },
    },
  }
})
