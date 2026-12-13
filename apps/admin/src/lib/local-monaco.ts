// All admin editors use the installed Monaco version. Load the editor and
// its workers from this deployment, including on offline installations.
import * as monaco from 'monaco-editor'
import { loader } from '@monaco-editor/react'
import YamlWorker from 'monaco-yaml/yaml.worker.js?worker'
import JsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import CssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import HtmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import TsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'

// Configure Monaco environment for web workers
// This needs to run before Monaco loads
if (typeof window !== 'undefined') {
    window.MonacoEnvironment = {
        getWorker(_, label) {
            switch (label) {
                case 'yaml':
                    return new YamlWorker()
                case 'json':
                    return new JsonWorker()
                case 'css':
                case 'scss':
                case 'less':
                    return new CssWorker()
                case 'html':
                case 'handlebars':
                case 'razor':
                    return new HtmlWorker()
                case 'typescript':
                case 'javascript':
                    return new TsWorker()
                default:
                    return new EditorWorker()
            }
        },
    }
}

loader.config({ monaco })

export { default, DiffEditor } from '@monaco-editor/react'
