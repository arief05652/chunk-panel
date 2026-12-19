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
    const setHeader = () => header.classList.toggle("is-scrolled", window.scrollY > 8);
    setHeader();
    window.addEventListener("scroll", setHeader, { passive: true });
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
      { opacity: [0, 1], y: [30, 0], scale: [0.96, 1] },
      { duration: 0.85, delay: 0.22, ease }
    );
  }

  root.querySelectorAll("[data-aurora]").forEach((blob, index) => {
    const dir = index % 2 === 0 ? 1 : -1;
    animate(
      blob,
      { x: [0, 30 * dir, 0], y: [0, -22 * dir, 0], scale: [1, 1.14, 1] },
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
    const container = marquee.parentElement;
    const template = marquee.firstElementChild ? marquee.firstElementChild.cloneNode(true) : null;
    const setupMarquee = () => {
      if (!container || !template) return;
      const containerWidth = container.clientWidth || 360;
      const itemWidth = template.getBoundingClientRect().width || 520;
      const copies = Math.max(1, Math.ceil(containerWidth / itemWidth));
      const group = document.createElement("div");
      group.className = "flex w-max";
      for (let i = 0; i < copies; i += 1) {
        group.appendChild(template.cloneNode(true));
      }
      const duplicate = group.cloneNode(true);
      duplicate.setAttribute("aria-hidden", "true");
      marquee.replaceChildren(group, duplicate);
    };
    setupMarquee();
    let resizeTimer = 0;
    window.addEventListener("resize", () => {
      window.clearTimeout(resizeTimer);
      resizeTimer = window.setTimeout(setupMarquee, 150);
    }, { passive: true });
    animate(marquee, { x: ["0%", "-50%"] }, { duration: 28, repeat: Infinity, ease: "linear" });
  }

  const hero = root.querySelector("[data-hero]");
  const heroCard = root.querySelector("[data-hero-card]");
  const heroParallax = root.querySelector("[data-hero-parallax]");
  if (desktop && hero && heroParallax) {
    scroll(
      animate(heroParallax, { y: [0, -42], rotateX: [0, 1.6] }, { ease: "linear" }),
      { target: hero, offset: ["start start", "end start"] }
    );
  }

  if (desktop) {
    root.querySelectorAll("[data-parallax]").forEach((el) => {
      const distance = Number(el.dataset.parallax || 0);
      if (!distance) return;
      const section = el.closest("[data-parallax-section]") || root;
      const inHero = Boolean(el.closest("[data-hero]"));
      scroll(
        animate(el, { y: [0, distance] }, { ease: "linear" }),
        { target: section, offset: inHero ? ["start start", "end start"] : ["start end", "end start"] }
      );
    });
  }

  if (finePointer && hero && heroCard) {
    const spotlight = root.querySelector("[data-hero-spotlight]");
    let raf = 0;
    let tilt = { rx: 0, ry: 0 };
    let spot = { x: 0, y: 0 };
    const applyTilt = () => {
      raf = 0;
      animate(
        heroCard,
        { rotateX: tilt.rx, rotateY: tilt.ry, transformPerspective: 1400 },
        { duration: 0.5, ease: "easeOut" }
      );
      if (spotlight) {
        animate(spotlight, { x: spot.x, y: spot.y }, { duration: 0.6, ease: "easeOut" });
      }
    };
    hero.addEventListener("pointermove", (event) => {
      const rect = hero.getBoundingClientRect();
      const px = (event.clientX - rect.left) / rect.width - 0.5;
      const py = (event.clientY - rect.top) / rect.height - 0.5;
      tilt = { rx: -py * 6, ry: px * 8 };
      spot = { x: px * 140, y: py * 110 };
      if (!raf) raf = requestAnimationFrame(applyTilt);
    });
    hero.addEventListener("pointerleave", () => {
      tilt = { rx: 0, ry: 0 };
      spot = { x: 0, y: 0 };
      if (!raf) raf = requestAnimationFrame(applyTilt);
    });
  }

  if (desktop) {
    root.querySelectorAll("[data-float]").forEach((el, index) => {
      const delay = Number(el.dataset.floatDelay || 0);
      animate(
        el,
        { y: [0, -12, 0], rotate: [-1.2, 1.2, -1.2] },
        { duration: 5.5 + index * 0.8, delay, repeat: Infinity, ease: "easeInOut" }
      );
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
