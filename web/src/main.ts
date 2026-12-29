import '@fontsource-variable/libre-franklin'
import { createApp } from 'vue'

import App from './App.vue'
import { appTheme } from './composables/useTheme'
import { createAppRouter } from './router'
import './style.css'

// The stored theme override is applied before the app mounts, so the first paint is in the chosen theme. This is
// done here, not by an inline script in index.html, which the content security policy forbids.
appTheme.restore()

createApp(App).use(createAppRouter()).mount('#app')
