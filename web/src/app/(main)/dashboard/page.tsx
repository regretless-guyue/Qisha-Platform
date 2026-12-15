"use client";

import { useEffect } from "react";

import { useRouter } from "next/navigation";

// Legacy dashboard entry: the Command Center at /qisha replaces it.
export default function DashboardPage() {
  const router = useRouter();

  useEffect(() => {
    router.replace("/qisha");
  }, [router]);

  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        minHeight: "60vh",
        color: "#8db7b8",
        fontFamily: "monospace",
        fontSize: 12,
      }}
    >
      rerouting to /qisha …
    </div>
  );
}
