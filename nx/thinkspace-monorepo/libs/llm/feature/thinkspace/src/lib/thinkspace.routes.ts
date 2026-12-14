import { ChangeDetectionStrategy, Component } from '@angular/core';
import { Routes } from '@angular/router';

@Component({
  selector: 'feature-thinkspace-route-slot',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
  host: { class: 'hidden' },
})
export class ThinkspaceRouteSlotComponent {}

export const THINKSPACE_ROUTES: Routes = [
  {
    path: ':spaceId/workbench',
    component: ThinkspaceRouteSlotComponent,
    data: { surface: 'workbench' },
  },
  {
    path: ':spaceId/chat/:chatId',
    component: ThinkspaceRouteSlotComponent,
    data: { surface: 'chat' },
  },
  {
    path: ':spaceId/chat',
    component: ThinkspaceRouteSlotComponent,
    data: { surface: 'chat' },
  },
  {
    path: '',
    pathMatch: 'full',
    component: ThinkspaceRouteSlotComponent,
    data: { surface: 'chat' },
  },
  {
    path: '**',
    redirectTo: '',
  },
];