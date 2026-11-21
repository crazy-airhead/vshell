import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import i18n from './locales'
import 'virtual:uno.css'
import './styles/global.css'

import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import jsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import cssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import htmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import tsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'

self.MonacoEnvironment = {
  getWorker(_: unknown, label: string) {
    if (label === 'json') return new jsonWorker()
    if (label === 'css' || label === 'scss' || label === 'less') return new cssWorker()
    if (label === 'html' || label === 'handlebars' || label === 'razor') return new htmlWorker()
    if (label === 'typescript' || label === 'javascript') return new tsWorker()
    return new editorWorker()
  },
}

const app = createApp(App)
app.use(createPinia())
app.use(i18n)
// Surface render errors instead of letting one throwing component update
// abort the whole scheduler flush — an uncaught render error freezes every
// other component's DOM with no visible symptom (ISSUE-0042's cert wizard
// freeze was exactly this: a vue-i18n compilation error in a placeholder).
app.config.errorHandler = (err, _instance, info) => {
  console.error('[vue]', info, err)
}
app.mount('#app')
