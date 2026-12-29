import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Toaster } from "sonner";
import "@fontsource-variable/inter";
import "@fontsource-variable/jetbrains-mono";
import "./index.css";
import App from "./App";
import { watchForUpdates } from "./lib/update";

import { desktop } from "./lib/core";
import { CoreConnection } from "./components/CoreConnection";

if (!desktop) watchForUpdates();

// A browser on another machine (a phone over Tailscale) needs the access key
// before the app can load anything; this Mac's own browser does not.
const remotePage = !desktop && !["localhost", "127.0.0.1", "[::1]"].includes(location.hostname);

const queryClient = new QueryClient({
  defaultOptions: {
    // Live events keep data fresh, so refetching on focus is not needed.
    queries: { staleTime: 30_000, refetchOnWindowFocus: false, retry: 1 },
  },
});

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        {desktop || remotePage ? (
          <CoreConnection>
            <App />
          </CoreConnection>
        ) : (
          <App />
        )}
        <Toaster
          position="top-right"
          closeButton
          toastOptions={{
            className: "!bg-panel !text-ink !border-line !shadow-float !rounded-xl !font-sans",
            descriptionClassName: "!text-ink-2",
            classNames: { closeButton: "!bg-panel !text-ink-2 !border-line hover:!text-ink" },
          }}
        />
      </BrowserRouter>
    </QueryClientProvider>
  </StrictMode>,
);
