import "./purge-retired-storage";
import "../../renderer/lib/apply-initial-theme";
import "@xterm/xterm/css/xterm.css";
import "../../renderer/styles.css";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { I18nextProvider } from "react-i18next";
import { appI18n } from "../../renderer/i18n";
import { queryClient } from "../../renderer/lib/query-client";
import { useUiStore } from "../../renderer/stores/ui-store";
import { useLocaleStore } from "../../renderer/stores/locale-store";
import { createThinRouter } from "./router";
import { SessionTopbarProvider } from "../../renderer/components/SessionTopbarPortal";

useUiStore.setState({ remoteHosts: true, developerMode: false, diagnostics: false });
void useLocaleStore.getState().load();
const router = createThinRouter(queryClient);
createRoot(document.getElementById("root")!).render(
	<I18nextProvider i18n={appI18n}>
		<QueryClientProvider client={queryClient}>
			<SessionTopbarProvider>
				<RouterProvider router={router} />
			</SessionTopbarProvider>
		</QueryClientProvider>
	</I18nextProvider>,
);
