/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        ink: {
          50: '#f7f7f5',
          100: '#eceae6',
          200: '#d9d5cd',
          300: '#b8b2a6',
          400: '#8a857b',
          500: '#6b665d',
          600: '#524e46',
          700: '#3d3a34',
          800: '#2a2823',
          900: '#1b1a16',
          950: '#121110',
        },
      },
      fontFamily: {
        sans: ['-apple-system', 'BlinkMacSystemFont', 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'sans-serif'],
        mono: ['ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace'],
      },
    },
  },
  plugins: [],
}
