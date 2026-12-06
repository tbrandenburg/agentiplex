import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@xyflow/react/xy-theme.css';
import './style.css';
import './public.css';
import App from './App.jsx';

createRoot(document.getElementById('root')).render(<StrictMode><App /></StrictMode>);
