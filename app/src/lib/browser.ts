import { createConnectTransport } from "@connectrpc/connect-web";

// Next serves the two live subscriptions on the web origin.
export const browserTransport = createConnectTransport({ baseUrl: "/rpc/api" });
