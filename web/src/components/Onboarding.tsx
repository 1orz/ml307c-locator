import { Button, Dialog, DialogActions, DialogContent, DialogTitle, List, ListItem, ListItemText } from '@mui/material'
import { useState } from 'react'
import { useT } from '../lib/i18n'

const KEY = 'ml307c_onboarded_v1'

// Read once at module load (outside render) so it doesn't violate render purity.
let alreadySeen = true
try {
  alreadySeen = localStorage.getItem(KEY) !== null
} catch {
  alreadySeen = true
}

// Onboarding shows a one-time first-run guide, dismissed permanently via localStorage.
export default function Onboarding() {
  const t = useT()
  const [open, setOpen] = useState(!alreadySeen)

  const dismiss = () => {
    try {
      localStorage.setItem(KEY, '1')
    } catch {
      /* private mode / storage disabled — just close */
    }
    setOpen(false)
  }

  const tips = [
    t('实时地图：查看所有设备位置，点标记看详情，仅刷新视野内的设备。'),
    t('电子围栏：画圆或多边形，支持定时布防与停留触发。'),
    t('通知推送：配置飞书 / 短信 / 邮件 / 浏览器推送，关掉网页也能收到告警。'),
    t('系统设置：切换中英文、主题、地图底图，并开启浏览器通知。'),
  ]

  return (
    <Dialog open={open} onClose={dismiss} maxWidth="xs" fullWidth>
      <DialogTitle>{t('欢迎使用 ML307C 定位平台')}</DialogTitle>
      <DialogContent>
        <List dense>
          {tips.map((tip) => (
            <ListItem key={tip} sx={{ display: 'list-item', pl: 0 }}>
              <ListItemText primary={tip} />
            </ListItem>
          ))}
        </List>
      </DialogContent>
      <DialogActions>
        <Button variant="contained" onClick={dismiss}>{t('知道了')}</Button>
      </DialogActions>
    </Dialog>
  )
}
