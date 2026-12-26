import type { Card, OverviewProject } from "../../types";

export interface OverviewSummary {
  totalProjects: number;
  failedCount: number;
  unstartedTotal: number;
  inflightTotal: number;
  activeProjectsCount: number;
  workingTotal: number;
  reviewTotal: number;
}

export function compareOverviewProjects(a: OverviewProject, b: OverviewProject): number {
  if (a.is_local_cwd !== b.is_local_cwd) {
    return a.is_local_cwd ? -1 : 1;
  }
  const lowerA = a.name.toLowerCase();
  const lowerB = b.name.toLowerCase();
  if (lowerA !== lowerB) {
    return lowerA < lowerB ? -1 : 1;
  }
  if (a.name !== b.name) {
    return a.name < b.name ? -1 : 1;
  }
  if (a.id !== b.id) {
    return a.id < b.id ? -1 : 1;
  }
  return 0;
}

export function sortOverviewProjects(projects: readonly OverviewProject[]): OverviewProject[] {
  return [...projects].sort(compareOverviewProjects);
}

export function sortInflightCards(cards: readonly Card[]): Card[] {
  const working: Card[] = [];
  const review: Card[] = [];
  for (const card of cards) {
    if (card.state === "working") {
      working.push(card);
    } else if (card.state === "review") {
      review.push(card);
    }
  }
  return [...working, ...review];
}

export function summarizeOverview(projects: readonly OverviewProject[]): OverviewSummary {
  let failedCount = 0;
  let unstartedTotal = 0;
  let inflightTotal = 0;
  let activeProjectsCount = 0;
  let workingTotal = 0;
  let reviewTotal = 0;

  for (const project of projects) {
    if (project.error) {
      failedCount += 1;
      continue;
    }
    const counts = project.counts;
    const backlog = counts?.backlog ?? 0;
    const todo = counts?.todo ?? 0;
    const working = counts?.working ?? 0;
    const review = counts?.review ?? 0;
    unstartedTotal += backlog + todo;
    inflightTotal += working + review;
    workingTotal += working;
    reviewTotal += review;
    const inflightCards = sortInflightCards(project.inflight ?? []);
    if (inflightCards.length > 0) {
      activeProjectsCount += 1;
    }
  }

  return {
    totalProjects: projects.length,
    failedCount,
    unstartedTotal,
    inflightTotal,
    activeProjectsCount,
    workingTotal,
    reviewTotal,
  };
}
