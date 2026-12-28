import { createConnectTransport } from "@connectrpc/connect-web";

// Next relays the RPCs a page calls directly, on the web origin.
export const browserTransport = createConnectTransport({ baseUrl: "/rpc/api" });
