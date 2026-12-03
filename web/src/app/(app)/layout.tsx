import AppShell from "@/components/AppShell";
import ScrollToTop from "@/components/ScrollToTop";

export default function AppLayout({ children }: { children: React.ReactNode }) {
  return <AppShell><ScrollToTop />{children}</AppShell>;
}
