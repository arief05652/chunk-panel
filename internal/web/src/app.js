import { animate, inView, scroll, stagger } from "motion";
import { initPanel } from "./panel.js";

initPanel();

const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
const landing = document.querySelector("[data-landing]");

if (landing && !reduceMotion) {
  try {
    initLanding(landing);
  } catch (error) {
    console.error("Chunk Panel motion init failed", error);
    revealAll(landing);
  }
}

function revealAll(root) {
  root.querySelectorAll("[data-hero-item], [data-hero-visual], [data-reveal], [data-reveal-item]").forEach((el) => {
    el.style.opacity = "";
    el.style.transform = "";
  });
}

function initLanding(root) {
  const ease = [0.22, 1, 0.36, 1];
  const finePointer = window.matchMedia("(hover: hover) and (pointer: fine)").matches;
  const desktop = window.matchMedia("(min-width: 768px)").matches;

  const progress = document.querySelector("[data-scroll-progress]");
  if (progress) {
    scroll(animate(progress, { scaleX: [0, 1] }, { ease: "linear" }));
  }

  const header = document.querySelector("[data-site-header]");
  if (header) {
    const setShadow = () => header.classList.toggle("shadow-lg", window.scrollY > 8);
    setShadow();
    window.addEventListener("scroll", setShadow, { passive: true });
  }

  const heroItems = Array.from(root.querySelectorAll("[data-hero-item]"));
  heroItems.forEach((el) => {
    el.style.opacity = "0";
  });
  animate(
    heroItems,
    { opacity: [0, 1], y: [24, 0] },
    { duration: 0.7, delay: stagger(0.09, { start: 0.08 }), ease }
  );

  const heroVisual = root.querySelector("[data-hero-visual]");
  if (heroVisual) {
    heroVisual.style.opacity = "0";
    animate(
      heroVisual,
      { opacity: [0, 1], y: [28, 0], scale: [0.96, 1] },
      { duration: 0.8, delay: 0.25, ease }
    );
  }

  root.querySelectorAll("[data-aurora]").forEach((blob, index) => {
    const dir = index % 2 === 0 ? 1 : -1;
    animate(
      blob,
      { x: [0, 28 * dir, 0], y: [0, -18 * dir, 0], scale: [1, 1.12, 1] },
      { duration: 11 + index * 3, repeat: Infinity, ease: "easeInOut" }
    );
  });

  const heroGlow = root.querySelector("[data-hero-glow]");
  if (heroGlow) {
    animate(
      heroGlow,
      { opacity: [0.55, 0.95, 0.55], scale: [1, 1.08, 1] },
      { duration: 6, repeat: Infinity, ease: "easeInOut" }
    );
  }

  const marquee = root.querySelector("[data-marquee]");
  if (marquee) {
    animate(marquee, { x: ["0%", "-50%"] }, { duration: 26, repeat: Infinity, ease: "linear" });
  }

  const hero = root.querySelector("[data-hero]");
  const heroCard = root.querySelector("[data-hero-card]");
  if (desktop && hero && heroCard) {
    scroll(
      animate(heroCard, { y: [0, -34], rotate: [0, 1.2] }, { ease: "linear" }),
      { target: hero, offset: ["start start", "end start"] }
    );
  }

  if (finePointer && hero && heroCard) {
    let raf = 0;
    let tilt = { rx: 0, ry: 0 };
    const applyTilt = () => {
      raf = 0;
      animate(
        heroCard,
        { rotateX: tilt.rx, rotateY: tilt.ry, transformPerspective: 1000 },
        { duration: 0.45, ease: "easeOut" }
      );
    };
    hero.addEventListener("pointermove", (event) => {
      const rect = hero.getBoundingClientRect();
      const px = (event.clientX - rect.left) / rect.width - 0.5;
      const py = (event.clientY - rect.top) / rect.height - 0.5;
      tilt = { rx: -py * 7, ry: px * 9 };
      if (!raf) raf = requestAnimationFrame(applyTilt);
    });
    hero.addEventListener("pointerleave", () => {
      tilt = { rx: 0, ry: 0 };
      if (!raf) raf = requestAnimationFrame(applyTilt);
    });
  }

  const soloReveals = Array.from(root.querySelectorAll("[data-reveal]"));
  soloReveals.forEach((el) => {
    el.style.opacity = "0";
  });
  soloReveals.forEach((el) => {
    inView(
      el,
      () => {
        animate(el, { opacity: [0, 1], y: [22, 0] }, { duration: 0.65, ease });
      },
      { amount: 0.15, margin: "0px 0px -8% 0px" }
    );
  });

  root.querySelectorAll("[data-reveal-group]").forEach((group) => {
    const items = Array.from(group.querySelectorAll("[data-reveal-item]"));
    if (!items.length) return;
    items.forEach((el) => {
      el.style.opacity = "0";
    });
    inView(
      group,
      () => {
        animate(
          items,
          { opacity: [0, 1], y: [24, 0], scale: [0.98, 1] },
          { duration: 0.65, delay: stagger(0.07), ease }
        );
        const lines = Array.from(group.querySelectorAll("[data-step-line]"));
        if (lines.length) {
          animate(
            lines,
            { scaleX: [0, 1] },
            { duration: 0.6, delay: stagger(0.12, { start: 0.15 }), ease }
          );
        }
      },
      { amount: 0.12, margin: "0px 0px -8% 0px" }
    );
  });

  const ctaGlow = root.querySelector("[data-cta-glow]");
  if (ctaGlow) {
    animate(
      ctaGlow,
      { x: [-40, 40, -40], opacity: [0.55, 0.95, 0.55] },
      { duration: 7, repeat: Infinity, ease: "easeInOut" }
    );
  }

  root.querySelectorAll("[data-faq]").forEach((details) => {
    const summary = details.querySelector("summary");
    const content = details.querySelector("[data-faq-content]");
    if (!summary || !content) return;
    let busy = false;
    summary.addEventListener("click", (event) => {
      event.preventDefault();
      if (busy) return;
      busy = true;
      if (details.open) {
        animate(
          content,
          { height: [content.scrollHeight + "px", "0px"], opacity: [1, 0] },
          { duration: 0.24, ease: "easeInOut" }
        ).finished.then(() => {
          details.open = false;
          content.style.height = "";
          content.style.opacity = "";
          busy = false;
        });
      } else {
        details.open = true;
        const height = content.scrollHeight;
        animate(
          content,
          { height: ["0px", height + "px"], opacity: [0, 1] },
          { duration: 0.3, ease }
        ).finished.then(() => {
          content.style.height = "auto";
          busy = false;
        });
      }
    });
  });
}
