"use client";
import { useEffect } from "react";

export default function MotionEffects() {
  useEffect(() => {
    const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const nodes = Array.from(document.querySelectorAll<HTMLElement>("[data-reveal]"));
    if (reduced || !nodes.length) {
      nodes.forEach(el => { el.dataset.revealed = "true"; });
      return;
    }

    document.documentElement.classList.add("motion-enabled");

    const viewportH = window.innerHeight;
    nodes.forEach(el => {
      const rect = el.getBoundingClientRect();
      if (rect.top < viewportH * 0.94) {
        el.dataset.revealed = "true";
      }
    });

    const observer = new IntersectionObserver(
      entries => {
        for (const entry of entries) {
          if (entry.isIntersecting) {
            (entry.target as HTMLElement).dataset.revealed = "true";
            observer.unobserve(entry.target);
          }
        }
      },
      { threshold: 0.12, rootMargin: "0px 0px -36px 0px" }
    );

    nodes.forEach(el => {
      if (el.dataset.revealed !== "true") observer.observe(el);
    });

    return () => {
      observer.disconnect();
      document.documentElement.classList.remove("motion-enabled");
    };
  }, []);

  return null;
}
