// Verify GhidraBoy import: language, memory blocks, functions found.
import ghidra.app.script.GhidraScript;

public class VerifyGB extends GhidraScript {
    @Override
    public void run() throws Exception {
        println("LANG: " + currentProgram.getLanguage().getLanguageID());
        println("COMPILER: " + currentProgram.getCompilerSpec().getCompilerSpecID());
        var blocks = currentProgram.getMemory().getBlocks();
        for (var b : blocks) {
            println("BLOCK: " + b.getName() + " " + b.getStart() + " size=0x" + Long.toHexString(b.getSize()));
        }
        int fns = currentProgram.getFunctionManager().getFunctionCount();
        println("FUNCTIONS: " + fns);
        var f = currentProgram.getFunctionManager().getFunctionAt(toAddr(0x0100));
        println("ENTRY FN: " + (f != null ? f.getName() : "none"));
        println("SYMBOLS: " + currentProgram.getSymbolTable().getNumSymbols());
    }
}
