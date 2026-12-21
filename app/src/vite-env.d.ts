/// <reference types="vite/client" />

interface Window {
  __mpBoot?: {
    promise: Promise<Response>;
  };
}
