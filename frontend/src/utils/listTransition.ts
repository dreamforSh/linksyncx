/**
 * 配合 <TransitionGroup name="list" @before-leave="pinLeavingElement"> 使用（样式见 style.css 的 .list-*）。
 *
 * 离场项在淡出期间仍占位的话，其余项要等它移除后才一次性跳上去，.list-move 无从发挥。
 * 这里在离场开始前把它按当前位置和尺寸绝对定位，脱离文档流，其余项即可同时平滑补位。
 * 容器需要是定位上下文（加 relative）。离场项是 Vue 即将移除的节点，内联样式不必还原。
 */
export function pinLeavingElement(el: Element): void {
  if (!(el instanceof HTMLElement)) return
  const { offsetLeft, offsetTop, offsetWidth, offsetHeight } = el
  el.style.position = 'absolute'
  el.style.left = `${offsetLeft}px`
  el.style.top = `${offsetTop}px`
  el.style.width = `${offsetWidth}px`
  el.style.height = `${offsetHeight}px`
  el.style.margin = '0'
}
