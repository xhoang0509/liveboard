import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import './styles.css';
import { applyTheme, loadThemePref } from './lib/theme';

// Áp theme trước render đầu tiên để không nháy sáng/tối sai.
applyTheme(loadThemePref());

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
