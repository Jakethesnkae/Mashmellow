package app.mashmellow;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.os.IBinder;

/** Tells Android that connections are open, so that it does not stop the app in the background. */
public class EngineService extends Service {
    static final String STOP = "stop";

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        if (intent != null && STOP.equals(intent.getAction())) {
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
            new Thread(() -> {
                mobile.Mobile.stop(); // saves recordings and ends every connection
                System.exit(0);
            }).start();
            return START_NOT_STICKY;
        }
        getSystemService(NotificationManager.class)
                .createNotificationChannel(new NotificationChannel("open", "Running", NotificationManager.IMPORTANCE_LOW));
        PendingIntent show = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop = PendingIntent.getService(this, 1, new Intent(this, EngineService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE);
        startForeground(1, new Notification.Builder(this, "open")
                .setSmallIcon(R.drawable.notification)
                .setContentTitle("Mashmellow is running")
                .setContentText("Your connections stay open in the background.")
                .setContentIntent(show)
                .addAction(new Notification.Action.Builder(null, "Close Mashmellow", stop).build())
                .build());
        return START_NOT_STICKY;
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
