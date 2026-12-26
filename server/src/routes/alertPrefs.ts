import { Router } from 'express';
import { asyncHandler } from '../lib/http';
import { getAlertPrefs, parseAlertPrefsInput, saveAlertPrefs } from '../lib/alertPrefs';
import { requireAuth } from '../middleware/auth';
import { csrfProtection } from '../middleware/csrf';

export const alertPrefsRouter = Router();
alertPrefsRouter.use(requireAuth);
alertPrefsRouter.use(csrfProtection);

alertPrefsRouter.get(
  '/',
  asyncHandler(async (req, res) => {
    res.json(await getAlertPrefs(req.auth!.id));
  })
);

alertPrefsRouter.put(
  '/',
  asyncHandler(async (req, res) => {
    const input = parseAlertPrefsInput(req.body);
    res.json(await saveAlertPrefs(req.auth!.id, input));
  })
);
