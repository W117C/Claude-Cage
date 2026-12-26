import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
export default defineConfig({
  plugins: [react()],
  base: "/",
  build: {
    outDir: "../internal/desktopclient/web",
    emptyOutDir: true,
    rolldownOptions: {
      input: { desktop: "index.html", mobile: "mobile.html" },
      output: { advancedChunks: { groups: [{ name: "vendor-react", test: /node_modules[\\/]react-dom/ }] } },
    },
  },
  server: { proxy: { "/api": { target: "http://localhost:17777", ws: true } } },
});
