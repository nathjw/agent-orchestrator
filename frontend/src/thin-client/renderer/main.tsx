import "./purge-retired-storage";
import "../../renderer/lib/apply-initial-theme";
import "@xterm/xterm/css/xterm.css";
import "../../renderer/styles.css";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { queryClient } from "../../renderer/lib/query-client";
import { useUiStore } from "../../renderer/stores/ui-store";
import { createThinRouter } from "./router";
import { SessionTopbarProvider } from "../../renderer/components/SessionTopbarPortal";

useUiStore.setState({ remoteHosts: true, developerMode: false, diagnostics: false });
const router = createThinRouter(queryClient);
createRoot(document.getElementById("root")!).render(
	<QueryClientProvider client={queryClient}>
		<SessionTopbarProvider>
			<RouterProvider router={router} />
		</SessionTopbarProvider>
	</QueryClientProvider>,
);
