import { Component, computed, input } from '@angular/core';
import { DecimalPipe } from '@angular/common';

export interface ChartPoint { t: number; v: number; }

/** Minimal SVG line chart (no libraries): a series over time, 0–100 by default.
 *  Gaps are drawn straight through; missing values must be filtered by the caller. */
@Component({
  selector: 'app-line-chart',
  template: `
    <div class="wrap">
      <div class="y">
        <span>{{ yMax() | number: '1.0-0' }}%</span>
        <span>{{ yMin() | number: '1.0-0' }}%</span>
      </div>
      <div class="plot">
        <svg [attr.viewBox]="'0 0 ' + W + ' ' + H" preserveAspectRatio="none" role="img" aria-label="Serie en el tiempo">
          @if (area()) { <path [attr.d]="area()" class="area" /> }
          @if (line()) { <path [attr.d]="line()" class="line" /> }
          @if (dots().length) {
            @for (p of dots(); track p[0]) { <circle [attr.cx]="p[0]" [attr.cy]="p[1]" r="2.6" /> }
          }
        </svg>
        <div class="x">
          <span>{{ fmt(t0()) }}</span>
          @if (t1() - t0() > 2 * 3600_000) { <span>{{ fmt((t0() + t1()) / 2) }}</span> }
          <span>{{ fmt(t1()) }}</span>
        </div>
      </div>
    </div>
  `,
  styles: [`
    .wrap { display: flex; gap: 0.5rem; align-items: flex-start; }
    .y {
      display: flex; flex-direction: column; justify-content: space-between; height: 15rem;
      padding: 0.25rem 0; text-align: right; font: var(--tui-typography-body-xs);
      color: var(--tui-text-secondary); min-width: 2.25rem;
    }
    .plot { flex: 1; min-width: 0; padding-right: 0.75rem; }
    svg { width: 100%; height: 15rem; display: block; overflow: visible; }
    .line { fill: none; stroke: var(--tui-background-accent-1); stroke-width: 2.2; vector-effect: non-scaling-stroke; stroke-linejoin: round; }
    .area { fill: color-mix(in srgb, var(--tui-background-accent-1) 18%, transparent); stroke: none; }
    circle { fill: var(--tui-background-accent-1); }
    .x { display: flex; justify-content: space-between; font: var(--tui-typography-body-xs); color: var(--tui-text-secondary); padding-top: 0.25rem; }
  `],
  imports: [DecimalPipe],
})
export class LineChart {
  readonly points = input<ChartPoint[]>([]);
  readonly min = input<number | null>(null);
  readonly max = input<number | null>(null);
  protected readonly W = 1000;
  protected readonly H = 240;

  protected readonly data = computed(() =>
    [...this.points()].filter((p) => Number.isFinite(p.t) && Number.isFinite(p.v)).sort((a, b) => a.t - b.t));

  protected readonly t0 = computed(() => this.data()[0]?.t ?? 0);
  protected readonly t1 = computed(() => this.data().at(-1)?.t ?? 0);
  protected readonly yMin = computed(() => this.min() ?? Math.min(...this.data().map((p) => p.v), 0));
  protected readonly yMax = computed(() => this.max() ?? Math.max(...this.data().map((p) => p.v), 1));

  private x(t: number): number {
    const span = this.t1() - this.t0();
    return span <= 0 ? this.W / 2 : ((t - this.t0()) / span) * this.W;
  }
  private y(v: number): number {
    const lo = this.yMin();
    const hi = Math.max(this.yMax(), lo + 1);
    return this.H - ((v - lo) / (hi - lo)) * this.H;
  }

  protected readonly line = computed(() => {
    const d = this.data();
    if (d.length < 2) return '';
    return d.map((p, i) => `${i ? 'L' : 'M'}${this.x(p.t).toFixed(1)} ${this.y(p.v).toFixed(1)}`).join(' ');
  });
  protected readonly area = computed(() => {
    const l = this.line();
    return l ? `${l} L${this.W} ${this.H} L0 ${this.H} Z` : '';
  });
  protected readonly dots = computed(() => {
    const d = this.data();
    if (d.length > 150) return [];
    return d.map((p) => [this.x(p.t), this.y(p.v)] as [number, number]);
  });

  protected fmt(t: number): string {
    if (!t) return '—';
    const date = new Date(t);
    const long = this.t1() - this.t0() > 30 * 3600_000;
    return new Intl.DateTimeFormat('es-CO', long
      ? { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }
      : { hour: '2-digit', minute: '2-digit' }).format(date);
  }
}
