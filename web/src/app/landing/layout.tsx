import type { Metadata } from "next";

export const metadata: Metadata = {
  title: "TeamGuess – get to know your colleagues playfully",
  description: "TeamGuess: the quiz game for teams. Learn names, faces and departments of your colleagues – with automatic questions from Microsoft 365 or an Excel import.",
};

export default function LandingLayout({ children }: { children: React.ReactNode }) {
  return children;
}
