import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import '@/shared/i18n';
import { MarkdownContent } from '@/components/ui/MarkdownContent';
import {
  AnimatedNumber,
  ChatLoaderDots,
  ChatLoaderPulse,
  CollapsibleMotion,
  HoldConfirmButton,
  ReasoningBlock,
  TextShimmer,
} from '@/components/ui/MotionPrimitives';

MotionGlobalConfig.skipAnimations = true;

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function wrap(ui: React.ReactElement) {
  return <LazyMotion features={domMax}>{ui}</LazyMotion>;
}

describe('MarkdownContent', () => {
  it('renders headings, lists, bold text, and code blocks instead of raw markdown', () => {
    const md = [
      '## 核心结论',
      '- **Steam** 愿望单特卖，折扣 80%。',
      '- 无需回复。',
      '',
      '```bash',
      'echo hello',
      '```',
    ].join('\n');

    const { container } = render(wrap(<MarkdownContent content={md} compact />));

    const h2 = container.querySelector('h2');
    expect(h2?.textContent).toBe('核心结论');
    expect(container.textContent).not.toContain('## 核心结论');

    const items = container.querySelectorAll('li');
    expect(items.length).toBe(2);
    expect(container.querySelector('strong')?.textContent).toBe('Steam');
    expect(container.querySelector('pre')?.textContent).toContain('echo hello');
    expect(screen.getByRole('button', { name: 'Copy code' })).toBeTruthy();
  });
});

describe('MotionPrimitives', () => {
  it('renders AnimatedNumber cleanly in non-custom-element environments', () => {
    render(wrap(<AnimatedNumber value={148} />));
    expect(screen.getByText('148')).toBeTruthy();
  });

  it('toggles CollapsibleMotion content cleanly', () => {
    const { rerender } = render(
      wrap(
        <CollapsibleMotion isOpen={false}>
          <div>折叠详情内容</div>
        </CollapsibleMotion>,
      ),
    );
    expect(screen.queryByText('折叠详情内容')).toBeNull();

    rerender(
      wrap(
        <CollapsibleMotion isOpen={true}>
          <div>折叠详情内容</div>
        </CollapsibleMotion>,
      ),
    );
    expect(screen.getByText('折叠详情内容')).toBeTruthy();
  });

  it('triggers HoldConfirmButton only after holding for the full duration', () => {
    vi.useFakeTimers();
    const onConfirm = vi.fn();

    render(
      wrap(
        <HoldConfirmButton duration={800} onConfirm={onConfirm}>
          长按确认彻底删除
        </HoldConfirmButton>,
      ),
    );

    const btn = screen.getByRole('button', { name: '长按确认彻底删除' });
    // Early release should not trigger
    fireEvent.keyDown(btn, { key: 'Enter' });
    vi.advanceTimersByTime(400);
    fireEvent.keyUp(btn, { key: 'Enter' });
    vi.advanceTimersByTime(600);
    expect(onConfirm).not.toHaveBeenCalled();

    // Full hold triggers once
    fireEvent.keyDown(btn, { key: 'Enter' });
    vi.advanceTimersByTime(820);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it('renders TextShimmer, ChatLoaderDots, and ChatLoaderPulse cleanly', () => {
    const { container } = render(
      wrap(
        <div>
          <TextShimmer>Thinking...</TextShimmer>
          <ChatLoaderDots label="Loading reply" />
          <ChatLoaderPulse label="Running tool" />
        </div>,
      ),
    );
    expect(container.querySelector('[data-slot="text-shimmer"]')).toBeTruthy();
    expect(screen.getByLabelText('Loading reply')).toBeTruthy();
    expect(screen.getByLabelText('Running tool')).toBeTruthy();
  });

  it('auto-expands ReasoningBlock while streaming and collapses after completion unless manually toggled', () => {
    vi.useFakeTimers();
    const { rerender } = render(
      wrap(
        <ReasoningBlock
          status="streaming"
          streamingLabel="Running 2 tools"
          completeLabel="Ran 2 tools"
          collapseDelay={500}
        >
          <div>trace step 1</div>
        </ReasoningBlock>,
      ),
    );
    expect(screen.getByText('trace step 1')).toBeTruthy();

    rerender(
      wrap(
        <ReasoningBlock
          status="complete"
          streamingLabel="Running 2 tools"
          completeLabel="Ran 2 tools"
          durationSeconds={3}
          collapseDelay={500}
        >
          <div>trace step 1</div>
        </ReasoningBlock>,
      ),
    );
    expect(screen.getByText('3s')).toBeTruthy();
    vi.advanceTimersByTime(600);
    // Still toggles cleanly via user click
    fireEvent.click(screen.getByRole('button'));
    expect(screen.getByText('trace step 1')).toBeTruthy();
  });
});
