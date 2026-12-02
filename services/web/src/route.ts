import { useEffect, useState } from "react";

// Hash routes keep the SPA a static bundle behind Caddy: #/ (dashboard, FR-9), #/accounts, #/imports,
// #/imports/<id>, #/holdings, #/securities/<id>, #/market, #/income, #/diversification, #/classifications,
// #/reconciliation, #/reconciliation/<snapshot id>.
export type Route =
  | { page: "dashboard" }
  | { page: "accounts" }
  | { page: "imports" }
  | { page: "import"; id: string }
  | { page: "holdings" }
  | { page: "security"; id: string }
  | { page: "market" }
  | { page: "income" }
  | { page: "diversification" }
  | { page: "classifications" }
  | { page: "reconciliation" }
  | { page: "snapshot"; id: string };

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, "").split("/").filter(Boolean);
  if (parts[0] === "imports" && parts[1]) return { page: "import", id: parts[1] };
  if (parts[0] === "imports") return { page: "imports" };
  if (parts[0] === "holdings") return { page: "holdings" };
  if (parts[0] === "market") return { page: "market" };
  if (parts[0] === "income") return { page: "income" };
  if (parts[0] === "diversification") return { page: "diversification" };
  if (parts[0] === "classifications") return { page: "classifications" };
  if (parts[0] === "reconciliation" && parts[1]) return { page: "snapshot", id: parts[1] };
  if (parts[0] === "reconciliation") return { page: "reconciliation" };
  if (parts[0] === "securities" && parts[1]) return { page: "security", id: parts[1] };
  if (parts[0] === "accounts") return { page: "accounts" };
  return { page: "dashboard" };
}

export function href(route: Route): string {
  if (route.page === "import") return `#/imports/${route.id}`;
  if (route.page === "security") return `#/securities/${route.id}`;
  if (route.page === "snapshot") return `#/reconciliation/${route.id}`;
  if (route.page === "dashboard") return "#/";
  return `#/${route.page}`;
}

export function navigate(route: Route) {
  window.location.hash = href(route);
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(window.location.hash));
  useEffect(() => {
    const onChange = () => setRoute(parseRoute(window.location.hash));
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return route;
}
