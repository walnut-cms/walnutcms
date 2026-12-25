import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@fontsource-variable/geist';
import '@fontsource-variable/jetbrains-mono';
import './index.css';
import App, { preloadRoute } from './App';
import { initI18n } from './i18n';
import { browserUILocale, storedUILocale } from './i18n/locales';

// The shared catalogs load before the first render, so the shell never
// flashes untranslated keys. Page catalogs load with their pages.
void initI18n(storedUILocale() ?? browserUILocale()).then(() => {
  // The page is fetched alongside the session check, not after it.
  preloadRoute(window.location.pathname);
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
});
