public class AppTest {
    public static void main(String[] args) {
        if (App.value() != 42) {
            System.err.println("fail");
            System.exit(1);
        }
    }
}