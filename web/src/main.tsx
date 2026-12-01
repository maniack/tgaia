import React from "react";
import { createRoot } from "react-dom/client";
import { MantineProvider, createTheme, Alert, Button } from "@mantine/core";
import { QueryClientProvider } from "@tanstack/react-query";
import "@mantine/core/styles.css";
import "./style.css";
import App from "./App";
import { client } from "./core";
class ErrorBoundary extends React.Component<
  { children: React.ReactNode },
  { failed: boolean }
> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? (
      <Alert color="red" title="This view could not be displayed" m="xl">
        Reload the workspace to recover. Unsaved changes may be lost.
        <Button display="block" mt="md" onClick={() => location.reload()}>
          Reload workspace
        </Button>
      </Alert>
    ) : (
      this.props.children
    );
  }
}
const nonce =
  document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content ||
  "";
createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <MantineProvider
      defaultColorScheme="auto"
      getStyleNonce={() => nonce}
      theme={createTheme({
        primaryColor: "blue",
        defaultRadius: "md",
        fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, sans-serif",
        headings: { fontFamily: "inherit" },
        fontSizes: { sm: "0.875rem", md: "1rem" },
      })}
    >
      <QueryClientProvider client={client}>
        <ErrorBoundary>
          <App />
        </ErrorBoundary>
      </QueryClientProvider>
    </MantineProvider>
  </React.StrictMode>,
);
