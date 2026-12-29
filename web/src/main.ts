import '@fontsource-variable/libre-franklin'
import { createApp } from 'vue'

import App from './App.vue'
import { appTheme } from './composables/useTheme'
import { createAppRouter } from './router'
import './style.css'

// The app takes over the stored theme, which public/theme.js has already applied to the page, before it mounts.
appTheme.restore()

createApp(App).use(createAppRouter()).mount('#app')
